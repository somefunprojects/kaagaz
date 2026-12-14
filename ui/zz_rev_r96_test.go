package ui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// Promise 4 (No yank): a late-landing open for the file currently in w.cur
// must not yank the caret/selection or steal focus when the person has used
// the screen (typed, moved focus to the review pane, or opened the close
// prompt) since the open was asked.
func TestZZRevR96NoYankSameFileAfterScreenUse(t *testing.T) {
	t.Run("typed in same file", func(t *testing.T) {
		w, _, s := gatedWorkspace(t, map[string]string{
			"a.go": "line1\nline2\nline3\nline4\nline5\n",
		})
		o, err := w.Want("a.go")
		if err != nil {
			t.Fatal(err)
		}
		defer o.End()
		// Person types at line 1 while the host/dt open is in flight.
		s.typeText("abc")
		beforeA, beforeB := w.FileEditor().Selection()
		if err := o.Show(s.h, &wire.LineRange{From: 4, To: 4}); err != nil {
			t.Fatal(err)
		}
		afterA, afterB := w.FileEditor().Selection()
		if afterA != beforeA || afterB != beforeB {
			t.Fatalf("late Open of same file yanked selection from (%d,%d) to (%d,%d) while person was typing", beforeA, beforeB, afterA, afterB)
		}
	})

	t.Run("focus moved to review pane", func(t *testing.T) {
		w, _, s := gatedWorkspace(t, map[string]string{
			"a.go": "line1\nline2\nline3\nline4\nline5\n",
		})
		o, err := w.Want("a.go")
		if err != nil {
			t.Fatal(err)
		}
		defer o.End()
		// Person moves keyboard focus to the review pane.
		w.keysMoved()
		w.focusSide(s.h, paneRight)
		if f := w.Focus(); f != "review" {
			t.Fatalf("precondition: focus=%q, want review", f)
		}
		if err := o.Show(s.h, &wire.LineRange{From: 4, To: 4}); err != nil {
			t.Fatal(err)
		}
		if f := w.Focus(); f != "review" {
			t.Fatalf("late Open of same file stole focus from review pane: focus=%q", f)
		}
	})

	t.Run("close prompt up", func(t *testing.T) {
		w, _, s := gatedWorkspace(t, map[string]string{
			"a.go": "line1\nline2\nline3\nline4\nline5\n",
		})
		s.typeText("dirty")
		if w.MayClose() {
			t.Fatal("precondition: MayClose should refuse with unsaved edits")
		}
		s.frame()
		if !w.CloseModalOpen() {
			t.Fatal("precondition: close prompt should be up")
		}
		beforeA, beforeB := w.FileEditor().Selection()
		o, err := w.Want("a.go")
		if err != nil {
			t.Fatal(err)
		}
		defer o.End()
		if err := o.Show(s.h, &wire.LineRange{From: 4, To: 4}); err != nil {
			t.Fatal(err)
		}
		afterA, afterB := w.FileEditor().Selection()
		if afterA != beforeA || afterB != beforeB {
			t.Fatalf("Open of same file yanked selection from (%d,%d) to (%d,%d) while close prompt was up", beforeA, beforeB, afterA, afterB)
		}
		if !o.Background() {
			t.Fatalf("Open of same file while close prompt is up reported Background=false")
		}
	})
}

// Promise 1 & 4: When two opens for the same path share one read in flight
// (older ctl.Show for line 1, newer w.Open for line 3), and the newer one
// shows first in land(), the older ctl.Show must not overwrite the strip
// with "x.go:1 shown" or publish EvFocus for line 1.
func TestZZRevR96DuplicatePathOlderControlShowAfterNewerOpen(t *testing.T) {
	w, g, s := gatedWorkspace(t, r96Files())
	hub := wire.NewHub(nil)
	ctl := NewControl(w, hub)

	var (
		evMu        sync.Mutex
		evs         []wire.Event
		initialDone bool
		initialCh   = make(chan wire.Event, 1)
		flushed     = make(chan struct{}, 1)
	)
	unsub, err := hub.Subscribe(context.Background(), wire.SubscribeRequest{}, func(ev wire.Event) {
		switch ev.Kind {
		case wire.EvFocus:
			evMu.Lock()
			if !initialDone {
				initialDone = true
				evMu.Unlock()
				initialCh <- ev
				return
			}
			evs = append(evs, ev)
			evMu.Unlock()
		case wire.EvEnd:
			select {
			case flushed <- struct{}{}:
			default:
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()
	select {
	case initEv := <-initialCh:
		if initEv.View == nil || initEv.View.Path != "a.go" || initEv.View.Lines != nil {
			t.Fatalf("unexpected initial subscribe EvFocus: %+v", initEv)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for initial subscribe EvFocus")
	}

	gx := g.gate(w.cfg.Root + "/x.go")
	infos, errs := showAsync(ctl, "x.go", &wire.LineRange{From: 1, To: 1})
	g.waitEntered(t, w.cfg.Root+"/x.go")

	// Newer open on the UI goroutine joins the same flight; its f.then runs
	// synchronously in land() before ctl.Show's c.do job runs.
	if err := w.Open(s.h, "x.go", &wire.LineRange{From: 3, To: 3}); err != nil {
		t.Fatal(err)
	}
	close(gx)
	if err := s.pumpUntil(errs); err != nil {
		t.Fatal(err)
	}
	info := <-infos
	s.settle()

	// Screen must still be at line 3.
	a, _ := w.FileEditor().Selection()
	line := w.tabs["x.go"].doc.Buf.Snapshot().Text().OffsetToPoint(a).Line + 1
	if line != 3 {
		t.Fatalf("shown line=%d, want 3", line)
	}
	// The older ctl.Show did NOT show line 1; it must not claim it did.
	if strings.Contains(w.Message(), "x.go:1 shown") {
		t.Fatalf("older ctl.Show overwrote strip with %q even though line 3 is shown", w.Message())
	}
	if info.Background || info.Lines != nil {
		t.Fatalf("older ctl.Show for already-in-front x.go returned Background=%v Lines=%v, want Background=false and Lines=nil (must not claim line 1 or background)", info.Background, info.Lines)
	}
	const wantNote = "not moved to line 1: screen in use"
	if info.Note != wantNote {
		t.Fatalf("older ctl.Show for already-in-front x.go returned Note=%q, want %q", info.Note, wantNote)
	}
	if w.inBg != nil {
		t.Fatalf("older ctl.Show for already-in-front x.go left w.inBg=%+v, want nil", w.inBg)
	}
	if _, ok := w.bgByPath["x.go"]; ok {
		t.Fatalf("older ctl.Show for already-in-front x.go left bgByPath entry for x.go (bgByPath=%v)", w.bgByPath)
	}
	// Flush the hub's FIFO delivery queue before reading evs so no event
	// published by Show can still be in flight.
	hub.Publish(wire.Event{Kind: wire.EvEnd, Reason: "flush"})
	select {
	case <-flushed:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out flushing hub subscriber")
	}
	evMu.Lock()
	gotEvs := append([]wire.Event(nil), evs...)
	evMu.Unlock()
	for _, ev := range gotEvs {
		if ev.View != nil && ev.View.Path == "x.go" && ev.View.Lines != nil && ev.View.Lines.From == 1 {
			t.Fatalf("older ctl.Show published EvFocus for line 1 when line 3 is on screen")
		}
	}
	if len(gotEvs) != 0 {
		t.Fatalf("older ctl.Show for already-in-front x.go published %d unexpected EvFocus event(s): %+v", len(gotEvs), gotEvs)
	}
}

// Promise 1: When two opens for the same path share one read in flight
// (older line 1, newer line 3) and both go to background because the person
// typed in a.go, showing the background tab must jump to the newest request's
// line 3, not the older request's line 1.
func TestZZRevR96DuplicatePathBackgroundKeepsNewestLines(t *testing.T) {
	w, g, s := gatedWorkspace(t, r96Files())
	gx := g.gate(w.cfg.Root + "/x.go")

	// Older request (off-UI Opening, line 1)
	o1, err := w.Want("x.go")
	if err != nil {
		t.Fatal(err)
	}
	defer o1.End()
	loadDone := make(chan error, 1)
	go func() { loadDone <- o1.Load(context.Background()) }()
	g.waitEntered(t, w.cfg.Root+"/x.go")

	// Newer request (UI Open, line 3) joins the same flight
	if err := w.Open(s.h, "x.go", &wire.LineRange{From: 3, To: 3}); err != nil {
		t.Fatal(err)
	}
	// Person types in a.go -> both go to background
	s.typeText("typed")
	close(gx)
	if err := s.pumpUntil(loadDone); err != nil {
		t.Fatal(err)
	}
	// Now o1.Show runs AFTER w.Open (n2) already went to background in land()
	if err := o1.Show(s.h, &wire.LineRange{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	// Person switches to the background tab
	if !w.showBackground(s.h) {
		t.Fatal("expected background open to be showable")
	}
	a, _ := w.FileEditor().Selection()
	line := w.tabs["x.go"].doc.Buf.Snapshot().Text().OffsetToPoint(a).Line + 1
	if line != 3 {
		t.Fatalf("background open jumped to line %d, want newest request's line 3", line)
	}
}

// Promise 2 & 5: With two hung reads in flight (x.go then y.go), pressing esc
// cancels y.go; pressing esc again must cancel x.go instead of leaving x.go
// permanently uncancellable.
func TestZZRevR96EscCancelsSecondPendingOpen(t *testing.T) {
	w, g, s := gatedWorkspace(t, r96Files())
	gx, gy := g.gate(w.cfg.Root+"/x.go"), g.gate(w.cfg.Root+"/y.go")
	defer close(gx)
	defer close(gy)

	if err := w.Open(s.h, "x.go", nil); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/x.go")
	if err := w.Open(s.h, "y.go", nil); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/y.go")
	s.frame()

	// First esc cancels y.go
	w.Event(s.h, port.Stroke{Key: port.KeyEscape})
	s.frame()
	if !strings.Contains(w.Message(), "cancelled") {
		t.Fatalf("after first esc: msg=%q, want cancelled", w.Message())
	}

	// Second esc should cancel x.go
	w.Event(s.h, port.Stroke{Key: port.KeyEscape})
	s.frame()

	w.mu.Lock()
	remaining := len(w.pending)
	w.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("after two esc presses for two pending opens: %d pending request(s) remain (x.go uncancellable)", remaining)
	}
}
