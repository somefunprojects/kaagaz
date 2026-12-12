package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamtfb3TickedLiveItemHeadStaysMarkDoneAfterBOMMerge checks that after
// a UTF-8 BOM merges cleanly into a ticked unfolded live item's open tab, the
// item's own HeadItem row no longer shows MarkDone (or stays folded) while its
// section box and file head already report changed.
//
// reviewcomp.Snapshot.copyChanged returns false whenever st.hasMutable() &&
// !st.hasCopy, and dropDriftedFolds only unfolds changedFolded items when
// snap.NeedsTabGuard(c) is true, so a live item named by changedFolded keeps
// MarkDone and stays folded on its own head row.
func TestZZXfamtfb3TickedLiveItemHeadStaysMarkDoneAfterBOMMerge(t *testing.T) {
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
	if cur, ok := r.w.rv.shown.Item(it.Content); !ok || cur.State != reviewdoc.Reviewed {
		t.Fatalf("premise: clean live item did not tick (%q)", r.w.Message())
	}
	for range 3 {
		r.s.frame()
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
	if row.Head == nil {
		t.Fatal("premise: nil Head")
	}
	for _, cell := range row.Head.Cells {
		if cell.Role == view.CellMark && cell.Mark == view.MarkDone {
			t.Errorf("FALSE MarkDone on item head: live item a.go's HeadItem still shows MarkDone (Reviewed=%v Folded=%v) after UTF-8 BOM merged",
				row.Head.Reviewed, row.Head.Folded)
		}
	}
}
