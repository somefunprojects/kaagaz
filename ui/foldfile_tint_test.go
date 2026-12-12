package ui

import "testing"

// A folded file has no excerpts: the added lines' "loading…" patch
// (patchTinted, its items made again when its tint settles) leaves it one
// row, folded, in a composite whose folded files are the workspace's, and
// it opens with its items again (piece 10 with added-tint).
func TestFoldedFileTintSettleKeepsItFolded(t *testing.T) {
	l, s := fcSurface(t, 6)
	defer l.Close()
	w := l.W
	ffFold(t, w, s, "a/a.go", true)
	before := w.ReviewComposite().Len()
	w.rv.code.tinted = append(w.rv.code.tinted, "a/a.go")
	w.patchTinted()
	for range 3 {
		s.frame()
	}
	if !w.fileFoldedNow("a/a.go") || len(ffItemsOf(w, "a/a.go")) != 0 {
		t.Fatal("the tint's patch opened the folded file")
	}
	if !w.ReviewComposite().FoldsFiles(w.rv.code.foldFiles) {
		t.Fatal("the tint's patch left a composite folding other files")
	}
	if n := w.ReviewComposite().Len(); n != before {
		t.Fatalf("the tint's patch of a folded file made %d rows, was %d", n, before)
	}
	if len(w.rv.code.tinted) != 0 && !w.rv.code.dirty {
		t.Fatal("the tint's names were dropped with no build to make them")
	}
	ffFold(t, w, s, "a/a.go", false)
	if len(ffItemsOf(w, "a/a.go")) < 2 {
		t.Fatal("opened after the tint's patch, the file shows no items")
	}
}
