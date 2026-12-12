package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZXfamtfb3TabOpenedBeforeLoadFormatChangeFalseTick compares a tab opened
// BEFORE the review loaded a BOM change (tab still clean and sure in format X
// while the review loaded format Y) against one opened after: because
// formatMovedSinceOpen compares current format against the tab's own open
// format (X == X), it returns false and markItem grants a false tick over X
// bytes while the painted review holds Y.
func TestZZXfamtfb3TabOpenedBeforeLoadFormatChangeFalseTick(t *testing.T) {
	r := newR77(t, func(r *r77Rig) {
		r.write("a.go", "package p\n\nfunc A() int {\n\treturn 1\n}\n")
	})
	aPath := filepath.Join(r.w.cfg.Root, "a.go")
	plain := []byte("package p\n\nfunc A() int {\n\treturn 2\n}\n")
	bom := append([]byte{0xEF, 0xBB, 0xBF}, plain...)
	if err := os.WriteFile(aPath, plain, 0o644); err != nil {
		t.Fatal(err)
	}
	r.reload()

	// Open tab BEFORE disk gains the BOM (open format = X: no BOM).
	if err := r.w.Open(r.s.h, aPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("a.go open in X", func() bool {
		tb := r.w.tabs["a.go"]
		return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
	})
	r.s.frame()

	// Hold the tab's store before the write: its watch would take the BOM in
	// within ~250 ms, long before r.reload() ends (the premise below).
	tb0 := r.w.tabs["a.go"]
	data, id, err := tb0.doc.Store.Read(context.Background(), aPath)
	if err != nil {
		t.Fatal(err)
	}
	orig := tb0.doc.Store
	tb0.doc.Store = &trStaleStore{Store: orig, data: data, id: id}
	defer func() { tb0.doc.Store = orig }()

	// Write Y (with BOM) to disk and reload the review (reading Y from disk),
	// without merging Y into the tab. Check the premise that the tab is still
	// clean, sure, and in format X (if the watcher already merged Y, skip the
	// premise rather than flaking).
	if err := os.WriteFile(aPath, bom, 0o644); err != nil {
		t.Fatal(err)
	}
	r.reload()

	tb := r.w.tabs["a.go"]
	_, _, mod, f, sure := tb.doc.StampSure()
	if mod || !sure || f.BOM {
		t.Fatalf("premise: expected tab clean, sure, no BOM; got mod=%v sure=%v bom=%v", mod, sure, f.BOM)
	}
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
	if snap := r.w.rv.code.src.Current(); snap.IsPastCap(it.Content) {
		t.Fatal("premise: expected within-cap item (!IsPastCap)")
	}

	r.w.markItem(it)
	if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
		t.Errorf("FALSE TICK: tab opened in X before review loaded Y(BOM) ticked live item a.go while still holding X (%q)", r.w.Message())
	}
}
