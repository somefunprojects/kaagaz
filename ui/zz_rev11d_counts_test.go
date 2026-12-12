package ui

import (
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// BIG. After an item changes under its mark (a letter typed into it, not
// yet saved), its head turns from grey to "changed", its lane says "0 of 1
// reviewed" (Snapshot.laneNow: "a lane's numbers are of this moment") and
// the fold keys no longer count it reviewed. The pane's header counts
// (Coverage, claim.Marks over rv.shown) still say "1 reviewed": two
// numbers on one screen disagree about the same item, and the one that is
// always in view (the header) is the one that still vouches for it.
func TestZZRev11dHeaderCountsDisagreeWithLaneAfterDrift(t *testing.T) {
	l, s := twoLaneSurface(t)
	defer l.Close()
	w := l.W
	snap := w.ReviewComposite()
	a := snap.Doc.Items[0].Content
	ha, _ := snap.Head(a)
	w.codeAction(s.h, ha, reviewcomp.ActMark)
	for range 3 {
		s.frame()
	}
	if st := w.ReviewComposite().Doc.Items[0].State; st != reviewdoc.Reviewed {
		t.Fatalf("premise: the first item is %v", st)
	}
	w.setFocus(s.h, paneLeft)
	if err := s.driver().GoTo("// Zero is"); err != nil {
		t.Fatal(err)
	}
	s.driver().Type("X")
	for range 3 {
		s.frame()
	}
	if !w.ReviewComposite().Drifted(a) {
		t.Fatal("premise: the typed letter did not change the item")
	}
	lanes := ""
	reviewedInLanes := 0
	for _, sg := range w.laneSegs() {
		lanes += sg.name + " done=" + strconv.Itoa(sg.done) + " lapsed=" + strconv.Itoa(sg.lapsed) + "; "
		reviewedInLanes += sg.done
	}
	cov, _ := w.Coverage()
	if reviewedInLanes == 0 && strings.HasPrefix(cov, "1 reviewed") {
		t.Fatalf("the lanes count 0 reviewed (%s) while the header says %q", lanes, cov)
	}
}
