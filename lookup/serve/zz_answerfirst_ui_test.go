package serve

// Answer first, confirm after (P1) in a real window: the jumped place is
// confirmed silently, or marked Stale (never jumped again), and the mark
// lasts while the caret stays there; a newer lookup or Close ends a confirm.

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

const (
	afUse = "package p\n\nfunc use() { Helper() }\n"
	afDef = "package p\n\nfunc Helper() {}\n"
)

// afWindow is revmapWindow with the answer-first definition of its files
// (diskGopls), each confirm passed through wrap (nil: as is).
func afWindow(t *testing.T, wrap func(lookupwire.Confirm) lookupwire.Confirm) *revmapWin {
	t.Helper()
	r := revmapWindow(t, "a.go", map[string]string{"a.go": afUse, "b.go": afDef})
	ws, err := workspace.Open(context.Background(), r.top)
	if err != nil {
		t.Fatal(err)
	}
	f := &feed{bufs: ui.NewControl(r.l.W, wire.NewHub(nil)).Unsaved, ov: &fakeOv{}, root: r.top}
	lk := lookupwire.New(lookup.New(ws, diskGopls{r.top}), f.sync).(lookupwire.Fast)
	fn := defFastFunc(lk, context.Background())
	r.l.W.SetDefFast(func(ctx context.Context, q ui.DefRequest) (wire.LookupResult, ui.Confirm, error) {
		v, c, err := fn(ctx, q)
		if c != nil && wrap != nil {
			c = ui.Confirm(wrap(lookupwire.Confirm(c)))
		}
		return v, c, err
	})
	return r
}

// def cmd-B's the Helper of a.go's use and waits for the answer and its
// confirm; the strip then.
func (r *revmapWin) def() string {
	r.t.Helper()
	r.open("a.go")
	r.ask("Helper()")
	msg := r.land()
	r.until("the confirm's outcome", func() bool { return !r.l.W.Busy() })
	r.frame()
	if r.l.W.Message() != "" {
		msg = r.l.W.Message()
	}
	return msg
}

func (r *revmapWin) onDef() {
	r.t.Helper()
	if r.l.W.Summary().File != "b.go" {
		r.t.Fatalf("not at the definition: %s (strip %q)", r.l.W.Summary().File, r.l.W.Message())
	}
}

// Quiet: the fast answer is confirmed with no word; a Go file changing
// after the answer (noisy) marks the place, and the mark outlives a note's
// time while the caret stays on it, and ends when it moves off.
func TestAnswerFirstWindowQuietThenNoisy(t *testing.T) {
	r := afWindow(t, nil)
	r.def() // the first walks: a Last
	if msg := r.def(); strings.Contains(msg, "Stale") || !strings.Contains(msg, "definition of Helper: b.go:3") {
		t.Fatalf("quiet: %q", msg)
	}
	r.onDef()
	r.disk("c.go", afDef) // another Helper, after the last walk: the confirm finds two
	msg := r.def()
	r.onDef()
	if want := "Stale · Helper · now 2 definitions"; msg != want {
		t.Fatalf("noisy: strip %q, want %q", msg, want)
	}
	r.sf.Frame(time.Now().Add(30 * time.Second)) // past a note's time (the strip's room holds "Stale")
	r.sf.Frame(time.Now().Add(31 * time.Second))
	if !r.shows("Stale") {
		t.Fatalf("the mark did not last on the place (strip %q)", r.l.W.Message())
	}
	r.l.W.Say("zq") // a poll's or a host's: shown its time, then the mark again
	r.sf.Frame(time.Now().Add(32 * time.Second))
	if !r.shows("zq") || r.shows("Stale") {
		t.Fatal("the other note was not shown")
	}
	r.sf.Frame(time.Now().Add(40 * time.Second))
	r.sf.Frame(time.Now().Add(41 * time.Second))
	if !r.shows("Stale") {
		t.Fatalf("the mark did not come back after another note (strip %q)", r.l.W.Message())
	}
	ed := r.l.W.FileEditor()
	ed.SelectRange(r.sf, 0, 0) // off the place
	r.frame()
	if got := r.l.W.Message(); strings.Contains(got, "Stale") {
		t.Fatalf("the mark outlived the caret moving off: %q", got)
	}
}

// The confirm's answer elsewhere: "Stale · X now path:line", no jump; a
// confirm that fails: "Stale · X" and why; the next lookup ends the mark.
func TestAnswerFirstWindowStaleWords(t *testing.T) {
	var modeV atomic.Value
	modeV.Store("")
	r := afWindow(t, func(c lookupwire.Confirm) lookupwire.Confirm {
		return func(ctx context.Context) (wire.LookupResult, bool, error) {
			v, _, err := c(ctx)
			switch modeV.Load().(string) {
			case "moved":
				v.Groups = append([]wire.HitGroup(nil), v.Groups...)
				for i := range v.Groups {
					hs := append([]wire.LookupHit(nil), v.Groups[i].Hits...)
					for j := range hs {
						hs[j].Line = 7
					}
					v.Groups[i].Hits = hs
				}
				return v, false, err
			case "failed":
				return wire.LookupResult{}, false, errors.New("gopls restarted")
			}
			return v, true, err
		}
	})
	r.def()
	modeV.Store("moved")
	if msg := r.def(); msg != "Stale · Helper now b.go:7" {
		t.Fatalf("moved: %q", msg)
	}
	r.onDef()
	if sel := r.l.W.FileEditor().Selections().Main(); r.text()[sel.From():sel.To()] != "Helper" {
		t.Fatalf("jumped again: selected %q", r.text()[sel.From():sel.To()])
	}
	modeV.Store("failed")
	if msg := r.def(); msg != "Stale · Helper · not confirmed: gopls restarted" { // a newer lookup: the old mark went
		t.Fatalf("failed: %q", msg)
	}
	modeV.Store("")
	if msg := r.def(); strings.Contains(msg, "Stale") {
		t.Fatalf("a newer lookup kept the mark: %q", msg)
	}
}

// Acceptance 5: the window closes while the confirm walks: the confirm's
// context ends, nothing waits on it.
func TestAnswerFirstWindowCloseDuringConfirm(t *testing.T) {
	var block atomic.Bool
	entered, out := make(chan struct{}, 1), make(chan error, 1)
	r := afWindow(t, func(c lookupwire.Confirm) lookupwire.Confirm {
		return func(ctx context.Context) (wire.LookupResult, bool, error) {
			if !block.Load() {
				return c(ctx)
			}
			entered <- struct{}{}
			<-ctx.Done()
			out <- ctx.Err()
			return wire.LookupResult{}, false, ctx.Err()
		}
	})
	r.def()
	block.Store(true)
	r.open("a.go")
	r.ask("Helper()")
	r.land()
	select {
	case <-entered:
	case <-time.After(15 * time.Second):
		t.Fatal("no confirm")
	}
	closed := make(chan struct{})
	go func() { r.l.Close(); close(closed) }()
	for _, ch := range []chan struct{}{closed} {
		select {
		case <-ch:
		case <-time.After(10 * time.Second):
			t.Fatal("Close hung on the confirm")
		}
	}
	select {
	case err := <-out:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("confirm ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the confirm outlived Close")
	}
}

// shows: text is painted on the screen.
func (r *revmapWin) shows(text string) bool {
	g := r.sf.Grid()
	for row := range g.Rows {
		if strings.Contains(g.RowText(row), text) {
			return true
		}
	}
	return false
}

// Esc while the confirm walks, the jump's selection still up (the editor
// takes that esc): the confirm ends, and the place is marked, not left
// unconfirmed and silent.
func TestAnswerFirstWindowEscEndsConfirmAndMarks(t *testing.T) {
	var block atomic.Bool
	entered := make(chan struct{}, 1)
	r := afWindow(t, func(c lookupwire.Confirm) lookupwire.Confirm {
		return func(ctx context.Context) (wire.LookupResult, bool, error) {
			if !block.Load() {
				return c(ctx)
			}
			entered <- struct{}{}
			<-ctx.Done()
			return wire.LookupResult{}, false, ctx.Err()
		}
	})
	r.def()
	block.Store(true)
	r.open("a.go")
	r.ask("Helper()")
	r.land()
	select {
	case <-entered:
	case <-time.After(15 * time.Second):
		t.Fatal("no confirm")
	}
	if m := r.l.W.FileEditor().Selections().Main(); m.Empty() {
		t.Fatal("the jump left no selection: this esc is not the one the editor takes")
	}
	r.key("Escape")
	r.until("the confirm's end", func() bool { return !r.l.W.Busy() })
	r.frame()
	if msg := r.l.W.Message(); msg != "Stale · Helper · not confirmed: cancelled" {
		t.Fatalf("after esc: %q", msg)
	}
}
