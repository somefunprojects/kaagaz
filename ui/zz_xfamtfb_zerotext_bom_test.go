package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZXfamtfbZeroTextItemBOMMergeFalseTick checks that an unfolded
// within-cap zero-text item (NeedsTabGuard=true, HasCopy=false, IsPastCap=false,
// such as a mode-only file change) refuses ticks after a UTF-8 BOM merges
// cleanly into its open tab while the painted review still holds the pre-BOM
// load.
//
// Because mod==false, sure==true and IsPastCap==false, both computeChangedFolded
// and zeroTextTabChanged skip tabLoaded and markItem grants a false tick.
func TestZZXfamtfbZeroTextItemBOMMergeFalseTick(t *testing.T) {
	r := newR77(t, func(r *r77Rig) {
		r.write("m.go", "package p\n\nfunc M() int {\n\treturn 1\n}\n")
	})
	mPath := filepath.Join(r.w.cfg.Root, "m.go")
	if err := os.Chmod(mPath, 0o755); err != nil {
		t.Fatal(err)
	}
	r.reload()

	var it *reviewdoc.Item
	for _, x := range r.w.rv.shown.Items {
		if x.NewPath == "m.go" {
			it = x
			break
		}
	}
	if it == nil {
		t.Fatal("premise: no m.go item")
	}
	if err := r.w.Open(r.s.h, mPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("m.go open and clean", func() bool {
		tb := r.w.tabs["m.go"]
		return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
	})
	r.s.frame()

	snap := r.w.rv.code.src.Current()
	if !snap.NeedsTabGuard(it.Content) || snap.HasCopy(it.Content) || snap.IsPastCap(it.Content) {
		t.Fatalf("premise: expected unfolded within-cap zero-text item, got guard=%v copy=%v pastCap=%v",
			snap.NeedsTabGuard(it.Content), snap.HasCopy(it.Content), snap.IsPastCap(it.Content))
	}
	if snap.Drifted(it.Content) {
		t.Fatal("premise: expected !Drifted on zero-text item")
	}

	painted := r.w.ReviewComposite().Doc
	_, release := p10finHoldReloads(t)
	defer release()

	tb := r.w.tabs["m.go"]
	bomBytes := append([]byte{0xEF, 0xBB, 0xBF}, []byte(tb.doc.Buf.Snapshot().Text().String())...)
	xfamtfbMergeClean(t, tb.doc, mPath, bomBytes)
	for range 3 {
		r.s.frame()
	}
	if r.w.ReviewComposite().Doc != painted {
		t.Fatal("premise: held reload was painted")
	}

	r.w.markItem(it)
	if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
		t.Errorf("FALSE TICK: markItem ticked unfolded zero-text item m.go after UTF-8 BOM merged into its tab (%q)", r.w.Message())
	}
}
