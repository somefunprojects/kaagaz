package ui

import (
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// BIG: A shown, unfolded zero-text item (an empty added file: NeedsTabGuard
// true, HasCopy false) ticked mid-build through an ordinary markItem (when the
// patch is skipped/refused), whose open tab then gains an unsaved edit: on the
// next frame dropDriftedFolds() unfolds it (deletes cv.fold[id] and refolds,
// invalidating changedFoldedCache). computeChangedFolded then checks
// d.Item(id).State on the PAINTED doc (still Open!) instead of w.rv.shown,
// skips the item, and progressNow() flips back to FALSE DONE over unsaved edits.
func TestZZDsd1ZeroTextItemMidBuildTickThenUnsavedEdit(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{
		"open.txt": "open\n",
		"gen/g.go": hstGen + "func g0() int {\n\treturn 1\n}\n\nfunc g1() int {\n\treturn 1\n}\n",
		"gen/h.go": hstGen + "func h0() int {\n\treturn 1\n}\n",
	}); err != nil {
		t.Fatal(err)
	}
	fcWrite(t, root, "gen/g.go", hstGen+"func g0() int {\n\treturn 2\n}\n\nfunc g1() int {\n\treturn 2\n}\n")
	fcWrite(t, root, "gen/h.go", hstGen+"func h0() int {\n\treturn 2\n}\n")
	fcWrite(t, root, "empty.txt", "") // newly added empty file -> zero-text item (NeedsTabGuard && !HasCopy)

	l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "empty.txt",
		Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	w := l.W
	s := newSurface(t, w)
	s.until("loaded", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown && w.tabs["empty.txt"] != nil
	})

	// Tick Generated first while settled, leaving ONLY empty.txt open.
	hstPress(t, w, s, false)

	z := hstItems(w, "empty.txt")
	if len(z) != 1 {
		t.Fatalf("premise: expected 1 item for empty.txt, got %d", len(z))
	}
	snap := w.ReviewComposite()
	if _, shown := snap.Head(z[0].Content); !shown {
		t.Fatal("premise: empty.txt item has no Head")
	}
	if !snap.NeedsTabGuard(z[0].Content) || snap.HasCopy(z[0].Content) {
		t.Fatalf("premise: expected NeedsTabGuard=true HasCopy=false, got NeedsTabGuard=%v HasCopy=%v",
			snap.NeedsTabGuard(z[0].Content), snap.HasCopy(z[0].Content))
	}

	// Start a sliced show build of Generated, toggle hide back (same == false),
	// then ONE ordinary markItem(z[0]) (w.reading() is false!).
	prev := codeStep
	codeStep = 20
	defer func() { codeStep = prev }()
	w.hideSection(reviewdoc.SectionGenerated, false)
	if !w.codeBuilding() {
		t.Fatal("premise: show build finished in one slice")
	}
	w.hideSection(reviewdoc.SectionGenerated, true)
	w.markItem(z[0])
	dsd1MidBuild(t, w)
	if !w.rv.shown.Progress().Done() {
		t.Fatalf("premise: not all reviewed (open=%v msg=%q)", hstOpen(w), w.Message())
	}

	// Type an unsaved edit into empty.txt.
	tb := w.tabs["empty.txt"]
	bs := tb.doc.Buf.Snapshot()
	cs, err := change.New(bs.Text().Len(), change.Replace{Start: 0, End: 0, Text: "unsaved text\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}

	// One frame runs dropDriftedFolds() (which unfolds z[0] and clears cv.fold[z[0]])
	// while the show build is still in flight.
	s.frame()
	dsd1MidBuild(t, w)

	p := w.progressNow()
	cov, _ := w.coverage()
	if p.Done() || p.LapsedItems < 1 || p.Reviewed >= p.Total {
		t.Errorf("FALSE DONE on zero-text item empty.txt ticked mid-build then edited (after dropDriftedFolds unfolded it): Done=%v Reviewed=%d/%d LapsedItems=%d cvFold=%v coverage=%q",
			p.Done(), p.Reviewed, p.Total, p.LapsedItems, w.rv.code.fold[z[0].Content], cov)
	}
}
