package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/wire"
)

// Promise §6.2: the next-item and previous-item keys always step stop to stop
// in a tour tab.
// When stop 1 is expanded over stop 2 of the same file, mbuf clips stop 2 to
// Window.Hide ("shown above"). tourStart ignores win.Hide and tourStep focuses
// stop 2; on the next frame List.keepFocusShown bounces focus back to stop 1,
// trapping CmdItemNext in an infinite loop so stop 3 is unreachable.
func TestZZNeonToursStepOverClippedStopDoesNotTrap(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "c line 2", "c line 7", "d line 4")
	w, h := x.l.W, x.s.h
	p := w.listResults()
	x.s.frame()
	if stopAt(p) != 0 {
		t.Fatalf("setup: caret at stop %d, want 0", stopAt(p))
	}
	// Expand stop 1 (c.go:2-3) downwards so it covers stop 2 (c.go:6-7).
	if !w.Run(h, CmdExcerptBelow) {
		t.Fatal("setup: CmdExcerptBelow did not act")
	}
	x.s.frame()
	if d := x.l.W.MultibufferDump(); !strings.Contains(d, "shown above") {
		t.Fatalf("setup: stop 2 was not clipped by expanded stop 1:\n%s", d)
	}

	// Stepping forward twice from stop 1 must reach stop 3 (d.go:4-4).
	if !w.Run(h, CmdItemNext) {
		t.Fatal("first CmdItemNext not taken")
	}
	x.s.frame()
	if !w.Run(h, CmdItemNext) {
		t.Fatal("second CmdItemNext not taken")
	}
	x.s.frame()
	if got := stopAt(p); got != 2 {
		t.Fatalf("after two next-item steps over a clipped stop: at stop %d (aim=%d, msg=%q), want stop 2", got, p.aim, w.Message())
	}
}

// Promise §6.2: stepping to a live stop after a tour of the same title replaces
// the tab must place the caret in that stop even when the key lands before the
// next frame paints (List.EditorOf reads stale l.snap instead of the current
// snapshot, returning nil and leaving p.aim set with KeepCaret=false).
func TestZZNeonToursStepBeforeFrameAfterReplace(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	// Keep pkg/b.go already open so mbuf binds it live immediately on Set.
	if err := x.l.W.Open(x.s.h, "pkg/b.go", &wire.LineRange{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	x.s.settle()
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "c line 2", "d line 4")
	w, h := x.l.W, x.s.h
	p := w.listResults()
	x.s.frame()
	if stopAt(p) != 0 {
		t.Fatalf("setup: caret at stop %d, want 0", stopAt(p))
	}

	// Replace the tour in place with pkg/b.go:1-2 as stop 2 (already live),
	// then press CmdItemNext before a frame repaints l.snap.
	again := strings.Replace(tourText, "pkg/c.go:6-7", "pkg/b.go:1-2", 1)
	req := tourOf(t, x, again)
	ctl := NewControl(w, wire.NewHub(nil))
	_, xs, err := ctl.checks().showTour(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.openTour(h, req.Title, req.Tour, xs, false); err != nil {
		t.Fatal(err)
	}
	if st, why := p.m.State(p.stops[1].code); st != mbuf.Live {
		t.Fatalf("setup: stop 2 state=%v (%s), want Live", st, why)
	}
	if !w.Run(h, CmdItemNext) {
		t.Fatal("CmdItemNext not taken")
	}
	x.s.frame()
	if got := stopAt(p); got != 1 {
		t.Fatalf("next-item before frame after replace: at stop %d (aim=%d, msg=%q), want stop 1", got, p.aim, w.Message())
	}
}

// Promise §6.2 & R51/R52: while a file is entered whole in place inside a tour
// tab (as undo R51/R52 does), pressing CmdItemNext must not unfocus the entered
// file and leave the tab with no caret and KeepCaret=false.
func TestZZNeonToursStepWhileFileEnteredDoesNotDropCaret(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "c line 2", "d line 4")
	w, h := x.l.W, x.s.h
	p := w.listResults()
	x.s.frame()
	if !w.mbEnterHere(h, p, 0) {
		t.Fatal("setup: mbEnterHere failed")
	}
	x.s.frame()
	if p.m.Entered() == "" {
		t.Fatal("setup: file not entered")
	}
	if f, ed := p.list.Focused(); f == 0 || ed == nil {
		t.Fatalf("setup: entered file has no caret (f=%d ed=%v)", f, ed)
	}

	w.Run(h, CmdItemNext)
	x.s.frame()
	if p.m.Entered() != "" {
		f, ed := p.list.Focused()
		if f == 0 || ed == nil || p.aim != 0 {
			t.Fatalf("CmdItemNext while file entered dropped the caret: entered=%q focus=%d ed=%v aim=%d msg=%q",
				p.m.Entered(), f, ed, p.aim, w.Message())
		}
	} else if got := stopAt(p); got < 0 {
		t.Fatalf("CmdItemNext exited entered file without landing on a stop: stop=%d aim=%d msg=%q",
			got, p.aim, w.Message())
	}
}
