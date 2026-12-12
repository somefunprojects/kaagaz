package ui

import (
	"testing"
)

// TestZZSGTickedPastCapCopyStaysFoldedOnUnsavedEdit checks R115 ("a changed
// item un-ticks and comes back open"): ticking a clean past-cap copy auto-folds
// it, and making an unsaved edit in its open tab must open the fold, not leave
// Head.Folded=true and its text rows Folded=true over changed code.
func TestZZSGTickedPastCapCopyStaysFoldedOnUnsavedEdit(t *testing.T) {
	r := newCLLateRig(t)
	it, _ := r.w.rv.shown.Item(r.modContent)
	r.w.markItem(it)
	r.s.frame()
	if !r.w.rv.code.fold[r.modContent] {
		t.Fatal("premise: clean tick did not auto-fold past-cap copy")
	}
	if !sgItemHead(t, r.w, r.modContent).Head.Folded {
		t.Fatal("premise: item head not folded after tick")
	}

	sgOpenAndType(t, r, r.modPath, "/*edit-while-folded*/ ")
	for range 3 {
		r.s.frame()
	}

	hd := sgItemHead(t, r.w, r.modContent)
	if hd.Head.Folded {
		t.Errorf("ticked past-cap copy %q stayed folded (Head.Folded=true, cv.fold=%v) after unsaved edit in open tab", r.modPath, r.w.rv.code.fold[r.modContent])
	}
	snap := r.w.ReviewComposite()
	for _, tid := range snap.Texts(r.modContent) {
		i, _ := snap.Index(tid)
		if snap.Item(i).Folded {
			t.Errorf("ticked past-cap copy %q text row stayed Folded=true after unsaved edit in open tab", r.modPath)
		}
	}
}
