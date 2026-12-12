package ui

// The fixes of slow-load review 5: esc is the pending request's only when
// nothing else takes it, and a late request does not take the pane from a
// person using the file that landed before it (R96 promise 4).

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// lateShow is review 5's yank set-up: the person opens b.go (read gated),
// the agent then asks to show c.go (read gated), b.go lands and is shown
// at once (R96: no wait for the newer request). It returns the Show's
// outcome channel and c.go's gate.
func lateShow(t *testing.T, w *Workspace, g *gateStore, s *surface) (chan wire.ViewInfo, chan error, chan struct{}) {
	t.Helper()
	gb := g.gate(w.cfg.Root + "/b.go")
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/b.go")
	ctl := NewControl(w, wire.NewHub(nil))
	gc := g.gate(w.cfg.Root + "/c.go")
	infos, errs := make(chan wire.ViewInfo, 1), make(chan error, 1)
	go func() {
		info, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "c.go", Lines: &wire.LineRange{From: 1, To: 1}}})
		infos <- info
		errs <- err
	}()
	g.waitEntered(t, w.cfg.Root+"/c.go")
	s.until("the note", func() bool { s.frame(); return strings.Contains(w.Message(), "opening c.go") })
	close(gb)
	s.until("b.go to show when it lands", func() bool { return w.Summary().File == "b.go" })
	return infos, errs, gc
}

// Used: the late Show answers ok in the background, the strip says how to
// show it, and cmd-alt-O shows it with its lines.
func TestSlowLoad6LateShowAfterUseIsBackground(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "bbb\n", "c.go": "ccc\n"})
	infos, errs, gc := lateShow(t, w, g, s)
	w.FileEditor().SelectRange(s.h, 0, 1)         // a selection change through the keys' editor...
	w.Event(s.h, port.Stroke{Key: port.KeyRight}) // ...and a key: the person is using b.go
	close(gc)
	if err := s.pumpUntil(errs); err != nil {
		t.Fatalf("background Show answered %v, want ok", err)
	}
	info := <-infos
	s.frame()
	if !info.Background {
		t.Fatalf("Show answered %+v: want Background", info)
	}
	if f := w.Summary().File; f != "b.go" {
		t.Fatalf("shown %q, want b.go kept", f)
	}
	if m := w.Message(); !strings.Contains(m, "c.go ready") || !strings.Contains(m, "ctrl-alt-shift-O") {
		t.Fatalf("strip %q: want c.go ready with the key", m)
	}
	if w.names["c.go"] == nil {
		t.Fatal("c.go's tab is not open")
	}
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'O', Mods: port.ModCtrl | port.ModAlt | port.ModShift})
	s.frame()
	if f := w.Summary().File; f != "c.go" {
		t.Fatalf("cmd-alt-O showed %q, want c.go", f)
	}
	if a, b := w.FileEditor().Selection(); a == b {
		t.Fatal("cmd-alt-O did not select the Show's lines")
	}
	// nothing more in the background: the key goes on to the editor
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'O', Mods: port.ModCtrl | port.ModAlt | port.ModShift})
	if f := w.Summary().File; f != "c.go" {
		t.Fatalf("a second cmd-alt-O showed %q", f)
	}
}

// Not used: the late Show is shown over the older file as before.
func TestSlowLoad6LateShowWithoutUseIsShown(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "bbb\n", "c.go": "ccc\n"})
	infos, errs, gc := lateShow(t, w, g, s)
	close(gc)
	if err := s.pumpUntil(errs); err != nil {
		t.Fatal(err)
	}
	if info := <-infos; info.Background {
		t.Fatal("Show in the background with no input of the person's")
	}
	s.frame()
	if f := w.Summary().File; f != "c.go" {
		t.Fatalf("shown %q, want c.go", f)
	}
}

// The person's own late open, landing after they typed in the older file,
// also stays in the background.
func TestSlowLoad6LateOpenOfTheKeysAfterUseIsBackground(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "bbb\n", "c.go": "ccc\n"})
	ctl := NewControl(w, wire.NewHub(nil))
	gb := g.gate(w.cfg.Root + "/b.go")
	sh := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "b.go"}})
		sh <- err
	}()
	g.waitEntered(t, w.cfg.Root+"/b.go")
	gc := g.gate(w.cfg.Root + "/c.go")
	if err := w.Open(s.h, "c.go", nil); err != nil { // newer, stalls
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/c.go")
	close(gb)
	if err := s.pumpUntil(sh); err != nil {
		t.Fatal(err)
	}
	if f := w.Summary().File; f != "b.go" {
		t.Fatalf("shown %q when it landed, want b.go", f)
	}
	w.TextInput().ReplaceText(0, 0, "x")
	close(gc)
	s.until("c.go's read to land", func() bool { s.frame(); return !w.Loading() })
	s.frame()
	if f := w.Summary().File; f != "b.go" {
		t.Fatalf("the late open yanked the pane to %s", f)
	}
	if m := w.Message(); !strings.Contains(m, "c.go ready") {
		t.Fatalf("strip %q", m)
	}
}

// The pending note says how to cancel; with no selection, esc in the file
// pane still cancels.
func TestSlowLoad6NoteSaysEscAndPlainEscCancels(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": "ccc\n"})
	sh, gc := pendingShow(t, w, g, s)
	defer close(gc)
	if m := w.Message(); !strings.Contains(m, "esc cancels") {
		t.Fatalf("pending note %q does not say how to cancel", m)
	}
	w.Event(s.h, port.Stroke{Key: port.KeyEscape})
	if m := w.Message(); m != "cancelled: opening c.go" {
		t.Fatalf("strip after esc %q", m)
	}
	if err := s.pumpUntil(sh); err == nil {
		t.Fatal("esc did not cancel the pending Show")
	}
}

// With a selection, the first esc collapses it and the second cancels.
func TestSlowLoad6SecondEscCancels(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": "ccc\n"})
	sh, gc := pendingShow(t, w, g, s)
	defer close(gc)
	w.FileEditor().SelectRange(s.h, 0, 7)
	w.Event(s.h, port.Stroke{Key: port.KeyEscape})
	if a, b := w.FileEditor().Selection(); a != b {
		t.Fatal("first esc did not collapse the selection")
	}
	w.Event(s.h, port.Stroke{Key: port.KeyEscape})
	if err := s.pumpUntil(sh); err == nil {
		t.Fatal("second esc did not cancel the pending Show")
	}
}
