package ui

import "testing"

// Open question 2: opened by the command (the host's palette, CmdReviewOrder)
// while the caret is in a file, the Order list goes on the review's side
// (openEntries: not asked from the review, so resultsSide), over the review.
// The first click on a stop brings the review back over it (landPlace →
// toReview), so the list is gone after one stop: each further stop needs
// the list opened again. Opened from the review (or its header button), the
// list sits beside the review and stays through every click.
func TestZZOrdlListStaysBesideReviewWhenOpenedFromFile(t *testing.T) {
	r := newOrderRig(t)
	if _, err := r.order("A.\nnotes.txt:5-6\n\nB.\nnotes.txt:21-26\n"); err != nil {
		t.Fatal(err)
	}
	r.w.Run(r.s.h, CmdFilePane) // the caret in the file, other.txt
	r.frames()
	if r.w.focusIs(kindReview) {
		t.Fatal("premise: the file has the keys")
	}
	r.w.Run(r.s.h, CmdReviewOrder)
	r.frames()
	if !r.w.orderShown() {
		t.Fatal("premise: the Order list is shown")
	}
	orderClick(r, orderRowPoint(t, r, orderStopKey(0), true))
	if _, ln := reviewCaretLine(r); ln != 5 {
		t.Fatalf("premise: stop 1 landed on line %d, want 5 (msg %q)", ln, r.w.Message())
	}
	if !r.w.orderShown() || !r.w.reviewShown() {
		t.Fatalf("after one click the Order list is shown %v, the review %v: the list went under the review it jumped to (order side %v, review side %v)",
			r.w.orderShown(), r.w.reviewShown(), r.w.whereIs(r.w.resultsTab(r.w.orderPane())), r.w.whereIs(r.w.reviewTab()))
	}
}
