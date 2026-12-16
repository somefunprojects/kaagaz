package ui

import (
	"testing"
)

// R117 B 3b last review, the off case beside the hidden one
// (zz_r117b_3b_last_hiddenowed_test.go): a full load owed behind a save's
// rows while the review is off (rv.off: nothing to load) asks the host for
// no frame; the workspace rests, and no load runs.
func TestR117b3bOwedLoadWithReviewOffAsksNoFrames(t *testing.T) {
	l, s, _, _ := r117b3bSaveRig(t)
	w := l.W
	w.blame.off = true // typing moves blame's aim; past blameRest (a slow run) its git job would hold Busy, which is not this test's subject
	fasts := w.rv.fasts
	release := r117b3blastHold(t)
	r117b3bSave(t, w, " println(\"off\") ")
	s.until("the save's fast load under way", func() bool { return w.rv.loading })
	w.rv.off = "the review could not be built: no such revision"
	release()
	s.until("the save's rows landed", func() bool { return w.rv.fasts > fasts && !w.rv.loading })
	if !w.rv.againNext {
		t.Fatalf("premise: no full load owed behind the save's rows")
	}
	loads := w.rv.loads
	if asked := r117b3bLastAskedFrames(w, s); asked > 2 {
		t.Errorf("a full load owed with the review off: %d of 50 frames asked the host for another frame", asked)
	}
	if w.Busy() {
		t.Errorf("Busy with the review off and a full load owed")
	}
	if w.rv.loads != loads {
		t.Errorf("a load ran with the review off")
	}
}
