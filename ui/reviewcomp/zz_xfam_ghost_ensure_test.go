package reviewcomp

import (
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamUnpaintedGhostEnsureOverwritesCurrentCopyTint: a past-cap copy
// that was never painted before moving leaves an unpainted ghost whose
// lv.ensure captures the earlier change fc1 (old1 -> newZ, CRLF -> LF).
// When the new item (fc2: old2 -> newZ, same New bytes, LF -> LF, no
// endings change and different removed line) paints first, it creates doc
// and installs t2 (fc2) in src.tints[doc]. When the ghost then paints
// (lv1.ensure), findCopyDoc returns that same doc (sameCopyNew matches),
// and makeTint's sameCopyFC check overwrites src.tints[doc] with t1 (fc1).
// The current item then paints the ghost's old diff and stale badge.
func TestZZXfamUnpaintedGhostEnsureOverwritesCurrentCopyTint(t *testing.T) {
	newZ := l9ZEndings // "package z\n\nfunc zf() int {\n\treturn 2 //nolint\n}\n"
	old1 := "package z\r\n\nfunc zf() int {\n\treturn 1 // old-from-ghost\n}\n"
	old2 := "package z\n\nfunc zf() int {\n\t// old-from-current-base\n\treturn 2 //nolint\n}\n"

	r := newL9Rig(t)
	r.old["b_mid.go"] = zzBLMidBig
	r.old["z_file.go"] = old1
	// Build 1: z_file.go is past the cap and UNPAINTED (paint=false).
	r.load(newZ, false, false)

	// Build 2: base changes old1 -> old2 (same New bytes, no endings change,
	// //nolint no longer added so z_file.go moves after b_mid.go); reader
	// stands on z_file.go so it leaves an unpainted ghost holding lv1 (fc1).
	r.old["z_file.go"] = old2
	doc2 := buildReviewDocWithDeletes(t, r.old, map[string]string{
		"a_cap.go": po4CapNew, "b_mid.go": l9Mid, "z_file.go": newZ,
	})
	o := r.opts
	o.Reader = po5CardOf(t, r.src.Current(), "z_file.go")
	r.opts = o
	r.src.Update(doc2, o)
	if len(r.src.ghosts) == 0 {
		t.Fatal("premise: expected an unpainted ghost for moved z_file.go")
	}

	snap := r.src.Current()
	// Find the current item's copy excerpt and the ghost's copy excerpt.
	curItems := findFileTextItems(snap, "z_file.go")
	if len(curItems) != 1 || curItems[0].Text.Doc != nil || curItems[0].Text.EnsureDoc == nil {
		t.Fatalf("premise: expected 1 unpainted current copy item for z_file.go, got %d", len(curItems))
	}
	var ghostEnsure func() *view.Document
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Text == nil || it.ID == curItems[0].ID || it.Text.EnsureDoc == nil {
			continue
		}
		if snap.ItemOf(it.ID) == nil { // ghost rows have nil itemState
			ghostEnsure = it.Text.EnsureDoc
			break
		}
	}
	if ghostEnsure == nil {
		t.Fatal("premise: could not find unpainted ghost TextItem")
	}

	// 1. Paint the current item FIRST: its removed row should be old2's.
	curDoc := curItems[0].Text.EnsureDoc()
	if curDoc == nil {
		t.Fatal("premise: current item EnsureDoc returned nil")
	}
	settle(t, r.src, doc2, o)
	winBefore, ok := curItems[0].Text.Window(curDoc.Buf.Snapshot())
	if !ok {
		t.Fatal("premise: current item Window failed before ghost paint")
	}
	var rowsBefore []string
	for _, blk := range winBefore.Blocks {
		rowsBefore = append(rowsBefore, blk.Lines...)
	}
	if !slices.Contains(rowsBefore, "\t// old-from-current-base") {
		t.Fatalf("premise: current item removed rows before ghost paint = %q, want old-from-current-base", rowsBefore)
	}

	// 2. Now paint the ghost (scroll back to it): it must NOT overwrite the
	// current item's tint on curDoc with fc1 (old-from-ghost / CRLF).
	ghostEnsure()
	settle(t, r.src, doc2, o)

	winAfter, ok := curItems[0].Text.Window(curDoc.Buf.Snapshot())
	if !ok {
		t.Fatal("current item Window failed after ghost paint")
	}
	var rowsAfter []string
	for _, blk := range winAfter.Blocks {
		rowsAfter = append(rowsAfter, blk.Lines...)
	}
	if slices.Contains(rowsAfter, "\treturn 1 // old-from-ghost") || !slices.Contains(rowsAfter, "\t// old-from-current-base") {
		t.Errorf("painting ghost overwrote current item's diff: removed rows became %q, want old-from-current-base (not old-from-ghost)", rowsAfter)
	}
	r.src.mu.Lock()
	tn := r.src.tints[curDoc]
	r.src.mu.Unlock()
	if tn != nil && tn.badge() != "" {
		t.Errorf("painting ghost poisoned current item's tint badge with %q, want empty", tn.badge())
	}
}
