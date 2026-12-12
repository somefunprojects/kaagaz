package ui

// Fixes of slow-load review 4: every pending request is visible and
// cancellable, and a hung newer request does not hide the older ones (R96:
// no request waits for another).

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// A follow whose Stat hangs says so, lets an older ready Show be shown
// when it lands (R96: no wait, no bound), and is still shown over it when
// its Stat answers (asked later, nothing used meanwhile).
func TestSlowLoadStalledFollowLetsOlderShowThenWins(t *testing.T) {
	w, st, s := statGatedWorkspace(t, map[string]string{
		"a.go": "see b.go:1 here\n",
		"b.go": "bbb\n",
		"c.go": "ccc\n",
	}, "b.go")
	sgate := st.sgate
	released := false
	defer func() {
		if !released {
			close(sgate)
		}
	}()
	ctl := NewControl(w, wire.NewHub(nil))
	gc := st.gate(w.cfg.Root + "/c.go")
	sh := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "c.go"}})
		sh <- err
	}()
	st.waitEntered(t, w.cfg.Root+"/c.go")
	w.FileEditor().SelectRange(s.h, 6, 6)
	w.Event(s.h, port.Stroke{Key: port.KeyEnter, Mods: port.ModAlt})
	<-st.entered
	if m := w.Message(); !strings.Contains(m, "following b.go") {
		t.Fatalf("a pending follow says nothing: strip %q", m)
	}
	close(gc)
	if err := s.pumpUntil(sh); err != nil {
		t.Fatalf("the older Show was not shown once the newer follow stalled: %v", err)
	}
	if f := w.Summary().File; f != "c.go" {
		t.Fatalf("shown %q, want c.go", f)
	}
	released = true
	close(sgate)
	s.until("the follow to show b.go", func() bool { s.frame(); return w.Summary().File == "b.go" })
}

// esc cancels the person's pending open: its read is cancelled, nothing is
// shown, and the strip says so.
func TestSlowLoadEscCancelsPendingOpen(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "bbb\n"})
	gb := g.gate(w.cfg.Root + "/b.go")
	defer close(gb)
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/b.go")
	s.frame()
	if m := w.Message(); !strings.Contains(m, "opening b.go") {
		t.Fatalf("strip %q", m)
	}
	w.Event(s.h, port.Stroke{Key: port.KeyEscape})
	if m := w.Message(); !strings.Contains(m, "cancelled") {
		t.Fatalf("esc on a pending open: strip %q", m)
	}
	s.until("the read to be cancelled", func() bool { s.frame(); _, e := g.count(w.cfg.Root + "/b.go"); return e == 1 && !w.Loading() })
	if f := w.Summary().File; f != "a.go" {
		t.Fatalf("shown %q after esc, want a.go", f)
	}
}

// esc cancels an agent's pending Show: it answers cancelled (final), not
// not-found.
func TestSlowLoadEscCancelsControlShow(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": "ccc\n"})
	ctl := NewControl(w, wire.NewHub(nil))
	gc := g.gate(w.cfg.Root + "/c.go")
	defer close(gc)
	sh := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "c.go"}})
		sh <- err
	}()
	g.waitEntered(t, w.cfg.Root+"/c.go")
	s.until("the note", func() bool { s.frame(); return strings.Contains(w.Message(), "opening c.go") })
	w.Event(s.h, port.Stroke{Key: port.KeyEscape})
	err := s.pumpUntil(sh)
	if !errors.Is(err, wire.ErrCancelled) || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("an agent's Show the person cancelled answered %v", err)
	}
}

// A control Show that runs out of time answers busy, not not-found.
func TestSlowLoadShowTimeoutIsBusy(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": "ccc\n"})
	ctl := NewControl(w, wire.NewHub(nil))
	gc := g.gate(w.cfg.Root + "/c.go")
	defer close(gc)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	sh := make(chan error, 1)
	go func() {
		_, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "c.go"}})
		sh <- err
	}()
	err := s.pumpUntil(sh)
	if !errors.Is(err, wire.ErrBusy) {
		t.Fatalf("a Show that ran out of time answered %v, want busy", err)
	}
}

// Starting a comment on the shown file (cmd-K) and esc-ing it is no use of
// the screen that turns a pending request away: it is shown when it lands.
func TestSlowLoadCommentOnShownFileSupersedesNothing(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": "ccc\n"})
	ctl := NewControl(w, wire.NewHub(nil))
	gc := g.gate(w.cfg.Root + "/c.go")
	sh := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "c.go"}})
		sh <- err
	}()
	g.waitEntered(t, w.cfg.Root+"/c.go")
	w.FileEditor().SelectRange(s.h, 0, 7)
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'K', Mods: port.ModCmd})
	s.frame()
	w.Event(s.h, port.Stroke{Key: port.KeyEscape}) // cancels the comment
	close(gc)
	if err := s.pumpUntil(sh); err != nil {
		t.Fatalf("cmd-K on the shown file superseded a pending Show: %v", err)
	}
	if f := w.Summary().File; f != "c.go" {
		t.Fatalf("shown %q, want c.go", f)
	}
}
