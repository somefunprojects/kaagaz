package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// paintedLapsedItems counts visible HeadItem rows in snap that paint MarkChanged
// ("changed since loaded") and are Reviewed in both snap.Doc and shown.
// Items folded into a file head or hidden in a collapsed section have no HeadItem
// row in snap and are NOT counted here.
func paintedLapsedItems(snap *reviewcomp.Snapshot, shown *reviewdoc.Doc) (totalChanged, reviewedBothChanged int) {
	if snap == nil || snap.Doc == nil || shown == nil {
		return 0, 0
	}
	for i := 0; i < snap.Len(); i++ {
		vi := snap.Item(i)
		if vi.Head == nil || vi.Head.Kind != view.HeadItem {
			continue
		}
		changed := false
		for _, c := range vi.Head.Cells {
			if c.Role == view.CellMark && c.Mark == view.MarkChanged {
				changed = true
				break
			}
		}
		if !changed {
			continue
		}
		totalChanged++
		if it := snap.ItemOf(vi.ID); it != nil && it.State == reviewdoc.Reviewed {
			if sit, ok := shown.Item(it.Content); ok && sit.State == reviewdoc.Reviewed {
				reviewedBothChanged++
			}
		}
	}
	return totalChanged, reviewedBothChanged
}

// TestZZHodr1HeadFewerLapsedThanPaintedItems walks frames through a sliced
// reload build (cur.Doc is old load L1, w.rv.shown is new load L2) and compares
// the head's lapsed count (w.progressNow()) against the number of visible,
// unfolded HeadItem rows painted as MarkChanged ("changed since loaded") below
// it in the same frame.
//
// The written limit of t3/head-one-doc-reload covers only items "with no rows
// of its own (folded, hidden)". However, w.changedFoldedList() also drives
// Snapshot.copyChanged() for VISIBLE, UNFOLDED item rows (items in a file
// opened from a fold in L1, zero-text items such as an empty added file, and
// read-only copy / format-moved items). Leaving w.changedFoldedList() out of
// lapsedShown() during the sliced reload makes the head report 0 lapsed (and
// even Done()==true) while visible, unfolded item rows right below it in the
// same frame paint MarkChanged ("changed since loaded") — outside the written
// limit.
func TestZZHodr1HeadFewerLapsedThanPaintedItems(t *testing.T) {
	filler := func(tag string) string {
		var b strings.Builder
		for i := range 30 {
			fmt.Fprintf(&b, "// %s filler %d\n", tag, i)
		}
		return b.String()
	}
	aBody := func(v string) string {
		var b strings.Builder
		b.WriteString("package a\n\n")
		for i := range 15 {
			fmt.Fprintf(&b, "func a%d() int {\n\treturn %s\n}\n\n", i, v)
		}
		return b.String()
	}

	bBase := "package b\n\nfunc b0() int {\n\treturn 1\n}\n\n" + filler("b")
	bV2 := "package b\n\nfunc b0() int {\n\treturn 2\n}\n\n" + filler("b")
	cBase := "package c\n\nfunc c0() int {\n\treturn 1\n}\n"
	cV2 := "package c\n\nfunc c0() int {\n\treturn 2\n}\n"

	walkReload := func(t *testing.T, w *Workspace, s *surface, root, label string) {
		t.Helper()
		oldDoc := w.rv.shown
		// Revert c/c.go to HEAD so L2 has a new ledger and every remaining item is ticked
		// (shown.Progress().Done() == true).
		fcWrite(t, root, "c/c.go", cBase)

		prev := codeStep
		codeStep = 0 // the build is held until the load has landed: it cannot end before the test looks
		defer func() { codeStep = prev }()

		loadsBefore := w.ReviewLoads()
		w.Run(s.h, CmdReviewReload)
		s.until("L2 landed while sliced build is in flight", func() bool {
			w.poll(s.h)
			return w.ReviewLoads() > loadsBefore && !w.rv.loading && w.rv.shown != nil && w.rv.shown != oldDoc && w.rv.shown.Ledger != oldDoc.Ledger
		})
		codeStep = 20
		if !w.codeBuilding() || w.ReviewComposite().Doc.Ledger == w.rv.shown.Ledger {
			t.Fatalf("%s: premise: expected sliced reload build in flight", label)
		}

		fewerFrames := 0
		firstFailLogged := false
		for f := 0; f < 400; f++ {
			cur := w.ReviewComposite()
			sameLedger := cur.Doc != nil && cur.Doc.Ledger == w.rv.shown.Ledger
			p := w.progressNow()
			totalChanged, revChanged := paintedLapsedItems(cur, w.rv.shown)
			if p.LapsedItems < revChanged || p.Lapsed < revChanged {
				fewerFrames++
				if !firstFailLogged {
					firstFailLogged = true
					cov, _ := w.coverage()
					t.Errorf("%s frame %d (sameLedger=%v): head reports fewer lapsed (LapsedItems=%d Lapsed=%d Done=%v cov=%q) than visible unfolded HeadItem rows painted MarkChanged below it (%d reviewed-both, %d total)",
						label, f, sameLedger, p.LapsedItems, p.Lapsed, p.Done(), cov, revChanged, totalChanged)
				}
			}
			if sameLedger {
				break
			}
			if !w.codeBuilding() {
				t.Fatalf("%s: build stopped without matching ledger on frame %d", label, f)
			}
			s.frame()
		}
		if fewerFrames > 0 {
			t.Logf("%s: head reported fewer lapsed than painted visible HeadItem rows on %d frames", label, fewerFrames)
		}
	}

	t.Run("visible_opened_from_fold_unsaved", func(t *testing.T) {
		dir := t.TempDir()
		root := filepath.Join(dir, "ws")
		if _, err := NewScratchWorkspace(root, map[string]string{
			"open.txt": "open\n",
			"a/a.go":   aBody("1"),
			"b/b.go":   bBase,
			"c/c.go":   cBase,
		}); err != nil {
			t.Fatal(err)
		}
		fcWrite(t, root, "a/a.go", aBody("2"))
		fcWrite(t, root, "b/b.go", bV2)
		fcWrite(t, root, "c/c.go", cV2)

		l, err := OpenLoop(LoopOptions{
			Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "b/b.go",
			Font: testFont(), ManualAgent: true, Strict: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		w := l.W
		s := newSurface(t, w)
		s.until("loaded", func() bool {
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown && w.tabs["b/b.go"] != nil
		})

		// Tick a/a.go and b/b.go (leaving c/c.go unticked; c/c.go reverts to HEAD in L2).
		var c tickCount
		if err := w.tickSome(append(hstItems(w, "a/a.go"), hstItems(w, "b/b.go")...), true, &c); err != nil {
			t.Fatal(err)
		}
		hstSettle(w, s)

		// Fold b/b.go, make an unsaved edit to b/b.go outside b0's live excerpt
		// window, then UNFOLD b/b.go so b0 is a VISIBLE, UNFOLDED HeadItem row
		// whose MarkChanged comes from changedFoldedList (openedIn) rather than
		// live-excerpt DriftedItems.
		ffFold(t, w, s, "b/b.go", true)
		dsd1EditTab(t, w, "b/b.go", "// b filler 25", "// b filler 25 edited")
		ffFold(t, w, s, "b/b.go", false)
		s.frame()

		_, revChanged := paintedLapsedItems(w.ReviewComposite(), w.rv.shown)
		if revChanged != 1 {
			t.Fatalf("premise: expected 1 visible unfolded HeadItem row painted MarkChanged for b0, got %d (drifted=%d cf=%d)",
				revChanged, len(w.ReviewComposite().DriftedItems()), len(w.changedFoldedList()))
		}
		if before := w.progressNow(); before.LapsedItems != 1 || before.Done() {
			t.Fatalf("premise: before reload expected LapsedItems=1 Done=false, got %+v", before)
		}

		walkReload(t, w, s, root, "visible_opened_from_fold_unsaved")
	})

	t.Run("visible_empty_added_file_unsaved", func(t *testing.T) {
		dir := t.TempDir()
		root := filepath.Join(dir, "ws")
		if _, err := NewScratchWorkspace(root, map[string]string{
			"open.txt": "open\n",
			"a/a.go":   aBody("1"),
			"c/c.go":   cBase,
		}); err != nil {
			t.Fatal(err)
		}
		fcWrite(t, root, "a/a.go", aBody("2"))
		fcWrite(t, root, "c/c.go", cV2)
		// Untracked empty added file: a visible, unfolded zero-text item (NeedsTabGuard && !HasCopy).
		fcWrite(t, root, "z/empty.go", "")

		l, err := OpenLoop(LoopOptions{
			Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "z/empty.go",
			Font: testFont(), ManualAgent: true, Strict: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		w := l.W
		s := newSurface(t, w)
		s.until("loaded", func() bool {
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown && w.tabs["z/empty.go"] != nil
		})

		zItems := hstItems(w, "z/empty.go")
		if len(zItems) != 1 {
			t.Fatalf("premise: expected 1 item for z/empty.go, got %d", len(zItems))
		}
		// Tick a/a.go and z/empty.go. Unfold z/empty.go's item if autoFold folded it so
		// its HeadItem row is visible and unfolded.
		var c tickCount
		if err := w.tickSome(append(hstItems(w, "a/a.go"), zItems...), true, &c); err != nil {
			t.Fatal(err)
		}
		hstSettle(w, s)

		// Unsaved edit to z/empty.go: zero-text item has no live excerpt to drift, so its
		// HeadItem row paints MarkChanged via copyChanged -> changedFoldedList.
		dsd1EditTab(t, w, "z/empty.go", "", "package z\n")
		s.frame()

		_, revChanged := paintedLapsedItems(w.ReviewComposite(), w.rv.shown)
		if revChanged != 1 {
			t.Fatalf("premise: expected 1 visible HeadItem row painted MarkChanged for z/empty.go, got %d (needsGuard=%v drifted=%d cf=%d)",
				revChanged, w.ReviewComposite().NeedsTabGuard(zItems[0].Content), len(w.ReviewComposite().DriftedItems()), len(w.changedFoldedList()))
		}
		if before := w.progressNow(); before.LapsedItems != 1 || before.Done() {
			t.Fatalf("premise: before reload expected LapsedItems=1 Done=false, got %+v", before)
		}

		walkReload(t, w, s, root, "visible_empty_added_file_unsaved")
	})
}
