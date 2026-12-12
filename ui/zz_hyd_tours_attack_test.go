package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// TestHydToursStepOverHiddenStopDoesNotTrap checks that stepping through a tour
// with two adjacent stops in the same file still reaches stop 3 after stop 1 is
// expanded over stop 2 ("shown above").
func TestHydToursStepOverHiddenStopDoesNotTrap(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	text := "# Adjacent\n\nOverview.\n\nFirst.\npkg/c.go:2-3\n\nSecond.\npkg/c.go:4-5\n\nThird.\npkg/d.go:4-4\n"
	if _, err := x.show(t, tourOf(t, x, text)); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "c line 2", "c line 5", "d line 4")
	w, h := x.l.W, x.s.h
	p := w.listResults()
	x.s.frame()
	if stopAt(p) != 0 {
		t.Fatalf("setup: caret at stop %d", stopAt(p))
	}
	// Expand stop 1 below so stop 2 becomes "shown above" (win.Hide).
	if !w.Run(h, CmdExcerptBelow) {
		t.Fatal("expand below failed")
	}
	d := x.waitMB(t, "shown above")
	if !strings.Contains(d, "shown above") {
		t.Fatalf("expected stop 2 hidden:\n%s", d)
	}
	if !w.Run(h, CmdItemNext) {
		t.Fatal("step to stop 2 rejected")
	}
	x.s.frame()
	if !w.Run(h, CmdItemNext) {
		t.Fatal("step to stop 3 rejected")
	}
	x.s.frame()
	if stopAt(p) != 2 {
		t.Fatalf("trapped before stop 3: at stop %d, aim=%d, msg=%q", stopAt(p), p.aim, w.Message())
	}
}

// TestHydToursStepBeforeFrameOnReplacedTour checks that stepping right after a
// same-title tour adds a new stop (before the next frame paints it) still lands
// the caret in the new stop instead of leaving KeepCaret off on its head.
func TestHydToursStepBeforeFrameOnReplacedTour(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	first := "# T\n\nFirst.\npkg/c.go:2-3\n\nEnd.\npkg/d.go:4-4\n"
	if _, err := x.show(t, tourOf(t, x, first)); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "c line 2", "d line 4")
	x.s.frame()

	// Replace with a new middle stop (pkg/b.go:1-2, not in l.snap yet),
	// calling openTour directly on the UI goroutine and stepping before Frame().
	w, h := x.l.W, x.s.h
	p := w.listResults()
	second := "# T\n\nFirst.\npkg/c.go:2-3\n\nMiddle.\npkg/b.go:1-2\n\nEnd.\npkg/d.go:4-4\n"
	req := tourOf(t, x, second)
	chk := NewControl(w, wire.NewHub(nil)).checks()
	_, xs, err := chk.showTour(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.openTour(h, req.Title, req.Tour, xs, false); err != nil {
		t.Fatal(err)
	}
	// Step before any frame paints the replaced entries.
	if !w.Run(h, CmdItemNext) {
		t.Fatal("step rejected")
	}
	x.waitMB(t, "b line 1")
	if stopAt(p) != 1 || p.aim != 0 || !p.list.KeepCaret {
		t.Fatalf("step before frame failed to enter new stop 2: stopAt=%d aim=%d KeepCaret=%v msg=%q",
			stopAt(p), p.aim, p.list.KeepCaret, w.Message())
	}
}

// TestHydToursStepWhileWholeFileEnteredInPlace checks that pressing item-step
// while a tour's file is entered in place does not drop focus or report a bogus
// "(no excerpt to put the cursor in)" on the whole-file view.
func TestHydToursStepWhileWholeFileEnteredInPlace(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "c line 2", "d line 4")
	w, h := x.l.W, x.s.h
	p := w.listResults()
	x.s.frame()
	id, _ := p.list.Focused()
	if !w.mbEnterHere(h, p, id) {
		t.Fatal("enter in place failed")
	}
	x.s.frame()
	if p.m.Entered() == "" {
		t.Fatal("not entered")
	}
	w.Run(h, CmdItemNext)
	x.s.frame()
	if f, _ := p.list.Focused(); f == 0 && p.m.Entered() != "" {
		t.Fatalf("step while entered in place dropped focus: aim=%d KeepCaret=%v msg=%q", p.aim, p.list.KeepCaret, w.Message())
	}
}

// TestHydToursStaleAimAfterSameTitleReplace checks that replacing a tour with
// the same title while aimed at a folded stop that the new tour drops does not
// leave p.aim pointing to the gone head with KeepCaret disabled.
func TestHydToursStaleAimAfterSameTitleReplace(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "c line 2", "d line 4")
	w, h := x.l.W, x.s.h
	p := w.listResults()
	x.s.frame()
	// Fold stop 1, step to stop 3, fold stop 3 -> aim is on stop 3's head, KeepCaret=false.
	w.Run(h, CmdFoldItem)
	w.Run(h, CmdItemNext)
	w.Run(h, CmdItemNext)
	w.Run(h, CmdFoldItem)
	x.s.frame()
	if p.aim == 0 || p.list.KeepCaret {
		t.Fatalf("setup: aim=%d KeepCaret=%v", p.aim, p.list.KeepCaret)
	}
	// Same title replaces stop 3 with pkg/b.go:1-2; stop 1 stays folded.
	again := strings.Replace(tourText, "pkg/d.go:4-4", "pkg/b.go:1-2", 1)
	if _, err := x.show(t, tourOf(t, x, again)); err != nil {
		t.Fatal(err)
	}
	x.s.frame()
	if p.aim != 0 {
		snap := p.m.Snapshot()
		found := false
		for i := range snap.Len() {
			if snap.Item(i).ID == p.aim {
				found = true
			}
		}
		if !found {
			t.Fatalf("stale aim %d points to removed stop 3 head (KeepCaret=%v)", p.aim, p.list.KeepCaret)
		}
	}
}
