package ui

import (
	"testing"
)

// R117 A, the front's ruling: Busy is true while a rebuild of the review is
// due (files landed, a diff settled), but a rebuild the review not on
// screen never runs (refreshCode waits till it is shown) must not hold
// Busy true for good: every wait on rest (kgz's settle, the tests', a
// host's) would hang. With the review shown again, the rebuild runs and
// the workspace comes to rest with the review built.
func TestBusyRebuildDueWhileReviewHidden(t *testing.T) {
	base, now := xcFile(20000, 20) // ~400 KB: an edit's diff is made off the UI goroutine
	l, s := chgLoop(t, map[string]string{"demo.go": base}, map[string]string{"demo.go": now}, "demo.go")
	w := l.W
	s.until("the review", func() bool { return !w.Busy() && len(w.ReviewItems()) > 0 && w.rv.code.doc != nil })
	w.cfg.Layout = LayoutFile // one side shown at a time: the side with the keys
	w.Run(s.h, CmdFilePane)
	s.frame()
	if w.reviewTab() == nil || w.reviewShown() || w.cur == nil || w.cur.path != "demo.go" {
		t.Fatalf("premise: the review tab is not open but hidden, the file shown (tab %v, shown %v)", w.reviewTab() != nil, w.reviewShown())
	}
	// a rebuild due with the code view's document let go (patchLanded
	// refused), and the file edited in its tab: its diff goes off the UI
	// goroutine and flips the file loading and back while the review is
	// hidden (SettleTints names it; patchTinted, with no document, asks
	// for the rebuild again)
	cv := &w.rv.code
	cv.dirty, cv.doc = true, nil
	s.typ("x")
	if !w.cur.doc.Modified() {
		t.Fatal("premise: the file was not edited")
	}
	busy := w.Busy()
	s.until("rest with the review hidden", func() bool { return !w.Busy() })
	if w.reviewShown() || !busy {
		t.Fatalf("premise: the review was shown (%v), or nothing was due after the edit (busy %v)", w.reviewShown(), busy)
	}
	w.Run(s.h, CmdReviewPane)
	s.until("the review built again", func() bool { return !w.Busy() && w.reviewShown() && cv.doc != nil && cv.doc == w.rv.shown })
	if len(w.ReviewItems()) == 0 {
		t.Fatal("no review items after the review is shown again")
	}
}
