package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZXfamTfrTickedLiveItemStaysFoldedAfterBOMMerge checks that an
// auto-folded ticked live item unfolds once a UTF-8 BOM merges cleanly into its
// open tab before the review reloads.
//
// Snapshot.copyChanged now clears MarkDone on the live item's head, but
// dropDriftedFolds only unfolds changedFolded items when snap.NeedsTabGuard(c)
// is true (ui/codeview.go:934) and Snapshot.changedUnderFold only checks
// st.drifted() (ui/reviewcomp/project.go:954), leaving the lapsed live item
// folded.
func TestZZXfamTfrTickedLiveItemStaysFoldedAfterBOMMerge(t *testing.T) {
	r := newR77(t, func(r *r77Rig) {
		r.write("a.go", "package p\n\nfunc A() int {\n\treturn 1\n}\n")
	})
	aPath := filepath.Join(r.w.cfg.Root, "a.go")
	if err := os.WriteFile(aPath, []byte("package p\n\nfunc A() int {\n\treturn 2\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.reload()

	var it *reviewdoc.Item
	for _, x := range r.w.rv.shown.Items {
		if x.NewPath == "a.go" {
			it = x
			break
		}
	}
	if it == nil {
		t.Fatal("premise: no a.go item")
	}
	if err := r.w.Open(r.s.h, aPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("a.go open and clean", func() bool {
		tb := r.w.tabs["a.go"]
		return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
	})
	r.s.frame()

	r.w.markItem(it)
	for range 3 {
		r.s.frame()
	}
	if !r.w.rv.code.fold[it.Content] {
		t.Fatal("premise: ticked live item did not auto-fold")
	}
	painted := r.w.ReviewComposite().Doc
	_, release := p10finHoldReloads(t)
	defer release()

	tb := r.w.tabs["a.go"]
	bom := append([]byte{0xEF, 0xBB, 0xBF}, []byte(tb.doc.Buf.Snapshot().Text().String())...)
	xfamtfb3MergeClean(t, tb.doc, aPath, bom)
	for range 3 {
		r.s.frame()
	}
	if r.w.ReviewComposite().Doc != painted {
		t.Fatal("premise: held reload was painted")
	}

	snap := r.w.ReviewComposite()
	hd, ok := snap.Head(it.Content)
	if !ok {
		t.Fatal("premise: no Head for a.go item")
	}
	idx, ok := snap.Index(hd)
	if !ok {
		t.Fatal("premise: no Index for a.go Head")
	}
	row := snap.Item(idx)
	if row.Folded || (row.Head != nil && row.Head.Folded) {
		t.Errorf("lapsed live item a.go stayed folded (row.Folded=%v head.Folded=%v cv.fold=%v) after UTF-8 BOM merged",
			row.Folded, row.Head != nil && row.Head.Folded, r.w.rv.code.fold[it.Content])
	}
}
