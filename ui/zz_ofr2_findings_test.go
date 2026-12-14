package ui

import (
	"slices"
	"strings"
	"testing"
)

// BIG: ui/oldversion.go:233,271 (oldFollowStep and oldFollowToggle gate on
// w.lay.onePane) and ui/frame.go:311,340 (doLayout sets onePane=true whenever
// !w.twoSides(), even in a wide LayoutSplit window).
//
// Cure added it: verified by running on d964d7852 in a separate worktree
// (before the cure, both subtests pass because oldFollowStep creates the
// second side via openEntries -> newSide, just as OpenOld does).
//
// In a wide LayoutSplit window with only one side open (!w.twoSides() — e.g.
// after moving the file tab into the review's side or moving the review tab to
// the left side and emptying the right side), CmdOldFollow falsely says
// "Old version follows review: on (needs two panes)" and stands down forever;
// and if following was already on when the person moves the review tab to
// paneLeft (round 1's reviewMovedToOldSide setup), following stops working and
// leaves the stale old tab hidden behind the review instead of carrying it to
// paneRight.
func TestZZOfr2SingleSideLayoutSplitStandsDownForever(t *testing.T) {
	t.Run("singleSideStartsInSplit", func(t *testing.T) {
		r := newOldRig(t)
		w, s := r.w, r.s
		// Move a.go into paneRight so settle() collapses to one side in LayoutSplit (1100px).
		w.focusSide(s.h, paneLeft)
		w.moveTab(s.h, paneRight)
		r.frames()
		if w.twoSides() {
			t.Fatal("premise: expected one side after moving only left tab to right")
		}
		big2500 := r.item("big.txt", 2500)
		r.keysOn(big2500)
		if !w.Run(s.h, CmdOldFollow) {
			t.Fatal("CmdOldFollow was not taken")
		}
		if got, want := w.Message(), "Old version follows review: on"; got != want {
			t.Errorf("wide LayoutSplit single-side strip %q, want %q", got, want)
		}
		r.frames()
		r.frames()
		if len(r.olds()) != 1 || r.only().title != "old: big.txt" {
			t.Fatalf("following stood down forever in wide LayoutSplit with one side (olds=%d)", len(r.olds()))
		}
	})

	t.Run("reviewMovedToOldSideStopsFollowing", func(t *testing.T) {
		r := newOldRig(t)
		w, s := r.w, r.s
		big2500, big101 := r.item("big.txt", 2500), r.item("big.txt", 101)

		r.keysOn(big2500)
		w.Run(s.h, CmdOldFollow)
		r.frames()
		r.frames()
		if p := r.only(); p.title != "old: big.txt" {
			t.Fatalf("premise: old tab %q", p.title)
		}
		// Move Review to paneLeft (paneRight empties -> !w.twoSides()).
		w.toReview(s.h)
		w.moveTab(s.h, paneLeft)
		r.frames()
		if w.whereIs(w.reviewTab()) != paneLeft || !w.focusIs(kindReview) {
			t.Fatalf("premise: review at %v focusIs=%v", w.whereIs(w.reviewTab()), w.focusIs(kindReview))
		}
		// Move to another item of big.txt in the review.
		r.keysOn(big101)
		p := r.only()
		if !w.twoSides() || w.whereIs(w.resultsTab(p)) != paneRight {
			t.Fatalf("following stood down instead of carrying old tab to paneRight (twoSides=%v oldSide=%v)",
				w.twoSides(), w.whereIs(w.resultsTab(p)))
		}
		if dump := strings.Join(p.list.Dump(), "\n"); !strings.Contains(dump, "line 0101") {
			t.Errorf("old tab did not move to line 0101:\n%s", dump)
		}
	})
}

// SMALL: ui/oldversion.go:49-51 (openOld clears w.rv.oldTab = nil whenever
// oldWhy(it) == "", even when rv.oldTab still holds another file's followed tab).
//
// Cure added the reachability (ran on d964d7852 in a second worktree: failed
// at premise "right-click menu did not open" because before the cure
// oldFollowStep killed the menu and switched rv.oldTab on frame 1; the cure's
// dropdown stand-down lets the person reach Open Old Version on multi.txt
// while rv.oldTab still holds old: big.txt, and openOld clears rv.oldTab = nil).
//
// While following is on and showing old: big.txt, right-clicking multi.txt in
// the review focuses multi.txt and opens the context menu while oldFollowStep
// stands down (w.dropdown.open()). Choosing "Open Old Version" from that menu
// clears w.rv.oldTab = nil before opening old: multi.txt, forgetting that
// old: big.txt was opened by following. Moving on to crlf.txt then leaks
// old: big.txt forever alongside old: multi.txt and old: crlf.txt.
func TestZZOfr2OpenOldFromMenuLeaksPreviousFollowedTab(t *testing.T) {
	r := newOldRig(t)
	w, s := r.w, r.s
	big2500, multi, crlf := r.item("big.txt", 2500), r.item("multi.txt", -1), r.item("crlf.txt", -1)

	r.keysOn(big2500)
	w.Run(s.h, CmdOldFollow)
	r.frames()
	r.frames()
	if p := r.only(); p.title != "old: big.txt" {
		t.Fatalf("premise: old tab %q", p.title)
	}

	l, snap := w.ReviewList(), w.ReviewComposite()
	l.ScrollToItem(snap.Texts(multi.Content)[0])
	r.frames()
	pt := ofrPointInText(t, w, "multi 0")
	meRclick(s, pt, 0)
	if !w.dropdown.isMenu() {
		t.Fatal("premise: right-click menu did not open")
	}
	mePressRow(t, s, "Open Old Version")
	r.frames()

	// Return to review and move on to a third file (crlf.txt).
	r.keysOn(crlf)
	var titles []string
	for _, p := range r.olds() {
		titles = append(titles, p.title)
	}
	if slices.Contains(titles, "old: big.txt") {
		t.Fatalf("after choosing Open Old Version on multi.txt from menu, moving to crlf.txt leaked followed tab old: big.txt: %v", titles)
	}
}
