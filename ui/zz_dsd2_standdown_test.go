package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZDsd2StandDownSlicedReload pins the stand-down during a sliced reload
// build (cur.Doc is of load L1, w.rv.shown is of load L2, L1.Ledger != L2.Ledger):
// a ticked folded item and a ticked hidden item whose open tabs match the NEW
// load L2 must not count lapsed beyond what the base ba630286e counts in the
// same state.
func TestZZDsd2StandDownSlicedReload(t *testing.T) {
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

	setup := func(t *testing.T, bInit, gInit string) (*Loop, *Workspace, *surface, string) {
		t.Helper()
		dir := t.TempDir()
		root := filepath.Join(dir, "ws")
		if _, err := NewScratchWorkspace(root, map[string]string{
			"open.txt": "open\n",
			"a/a.go":   aBody("1"),
			"b/b.go":   "package b\n\nfunc b0() int {\n\treturn 1\n}\n\n" + filler("b"),
			"c/c.go":   "package c\n\nfunc c0() int {\n\treturn 1\n}\n",
			"gen/g.go": hstGen + "func g0() int {\n\treturn 1\n}\n\n" + filler("g"),
		}); err != nil {
			t.Fatal(err)
		}
		fcWrite(t, root, "a/a.go", aBody("2"))
		fcWrite(t, root, "b/b.go", bInit)
		fcWrite(t, root, "c/c.go", "package c\n\nfunc c0() int {\n\treturn 2\n}\n")
		fcWrite(t, root, "gen/g.go", gInit)

		l, err := OpenLoop(LoopOptions{
			Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "b/b.go",
			Font: testFont(), ManualAgent: true, Strict: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		w := l.W
		s := newSurface(t, w)
		s.until("loaded", func() bool {
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown && w.tabs["b/b.go"] != nil
		})
		if err := w.Open(s.h, "gen/g.go", nil); err != nil {
			t.Fatal(err)
		}
		s.until("gen/g.go tab open", func() bool { return w.tabs["gen/g.go"] != nil })
		if !w.rv.hide.Has(reviewdoc.SectionGenerated) {
			t.Fatal("premise: SectionGenerated not hidden")
		}
		return l, w, s, root
	}

	triggerSlicedReload := func(t *testing.T, w *Workspace, s *surface, oldDoc *reviewdoc.Doc) {
		t.Helper()
		prev := codeStep
		codeStep = 0 // the build is held until the load has landed: it cannot end before the test looks
		t.Cleanup(func() { codeStep = prev })

		loadsBefore := w.ReviewLoads()
		w.Run(s.h, CmdReviewReload)
		s.until("new reload landed in w.rv.shown while sliced reload build is in flight", func() bool {
			w.poll(s.h)
			return w.ReviewLoads() > loadsBefore && !w.rv.loading && w.rv.shown != nil && w.rv.shown != oldDoc && w.rv.shown.Ledger != oldDoc.Ledger
		})
		codeStep = 20
		cur := w.ReviewComposite()
		if !w.codeBuilding() || cur.Doc == nil || cur.Doc.Ledger == w.rv.shown.Ledger {
			t.Fatalf("premise: expected sliced reload build (building=%v curDocNil=%v sameLedger=%v)",
				w.codeBuilding(), cur.Doc == nil, cur.Doc != nil && cur.Doc.Ledger == w.rv.shown.Ledger)
		}
	}

	t.Run("tabs_match_both_loads", func(t *testing.T) {
		bV2 := "package b\n\nfunc b0() int {\n\treturn 2\n}\n\n" + filler("b")
		gV2 := hstGen + "func g0() int {\n\treturn 2\n}\n\n" + filler("g")
		_, w, s, root := setup(t, bV2, gV2)

		// Tick a/a.go, b/b.go, gen/g.go (leaving c/c.go unticked so c/c.go triggers reload L2 cleanly).
		var c tickCount
		tickThese := append(hstItems(w, "a/a.go"), hstItems(w, "b/b.go")...)
		tickThese = append(tickThese, hstItems(w, "gen/g.go")...)
		if err := w.tickSome(tickThese, true, &c); err != nil {
			t.Fatal(err)
		}
		hstSettle(w, s)
		ffFold(t, w, s, "b/b.go", true)
		if r := w.rv.shown.Progress().Reviewed; r != len(tickThese) {
			t.Fatalf("premise: expected %d reviewed before reload, got %d", len(tickThese), r)
		}

		oldDoc := w.rv.shown
		fcWrite(t, root, "c/c.go", "package c\n\nfunc c0() int {\n\treturn 3\n}\n")
		triggerSlicedReload(t, w, s, oldDoc)

		p := w.progressNow()
		sum := w.Summary()
		cov, _ := w.coverage()
		t.Logf("STANDDOWN tabs_match_both_loads: Reviewed=%d Open=%d LapsedItems=%d Lapsed=%d Total=%d Done=%v Summary={Reviewed:%d Lapsed:%d Total:%d} cov=%q",
			p.Reviewed, p.Unreviewed+p.LapsedItems, p.LapsedItems, p.Lapsed, p.Total, p.Done(), sum.Reviewed, sum.Lapsed, sum.Total, cov)
		if p.LapsedItems != 0 || p.Lapsed != 0 {
			t.Errorf("FALSE RED: expected 0 lapsed when folded/hidden tabs match new load (and old), got LapsedItems=%d Lapsed=%d", p.LapsedItems, p.Lapsed)
		}
	})

	t.Run("tabs_match_new_load_added_sibling_lapsed_in_new", func(t *testing.T) {
		bV2 := "package b\n\nfunc b0() int {\n\treturn 2\n}\n\n" + filler("b")
		gV2 := hstGen + "func g0() int {\n\treturn 2\n}\n\n" + filler("g")
		_, w, s, root := setup(t, bV2, gV2)

		// Tick b0 and g0 (plus a/a.go and c/c.go) and fold b/b.go.
		var c tickCount
		if err := w.tickSome(append(hstItems(w, "b/b.go"), hstItems(w, "gen/g.go")...), true, &c); err != nil {
			t.Fatal(err)
		}
		hstSettle(w, s)
		ffFold(t, w, s, "b/b.go", true)

		oldDoc := w.rv.shown
		bV3 := bV2 + "\nfunc b1() int {\n\treturn 3\n}\n"
		gV3 := gV2 + "\nfunc g1() int {\n\treturn 3\n}\n"
		_, release := p10finHoldReloads(t)
		dsd1MergeWrite(t, w, "b/b.go", bV3)
		dsd1MergeWrite(t, w, "gen/g.go", gV3)
		fcWrite(t, root, "c/c.go", "package c\n\nfunc c0() int {\n\treturn 3\n}\n")
		release()

		triggerSlicedReload(t, w, s, oldDoc)

		// b0 and g0 remain Reviewed in w.rv.shown, and their tabs match L2.
		sp := w.rv.shown.Progress()
		p := w.progressNow()
		sum := w.Summary()
		cov, _ := w.coverage()
		cur := w.ReviewComposite()
		t.Logf("STANDDOWN tabs_match_new_load_added_sibling_keeps_tick: shownProg={Rev:%d Unrev:%d LapsedItems:%d Lapsed:%d Total:%d} progressNow={Reviewed:%d Open:%d LapsedItems:%d Lapsed:%d Total:%d Done:%v} Summary={Reviewed:%d Lapsed:%d Total:%d} curDrifted=%d cov=%q",
			sp.Reviewed, sp.Unreviewed, sp.LapsedItems, sp.Lapsed, sp.Total,
			p.Reviewed, p.Unreviewed+p.LapsedItems, p.LapsedItems, p.Lapsed, p.Total, p.Done(), sum.Reviewed, sum.Lapsed, sum.Total, cur.ReviewedDrifted(), cov)
		// Base ba630286e counts cur.ReviewedDrifted() on top of shownProg.LapsedItems.
		if p.LapsedItems > sp.LapsedItems+2 || p.Lapsed > sp.Lapsed+2 {
			t.Errorf("counted more lapsed (%d/%d) than expected (%d/%d)", p.LapsedItems, p.Lapsed, sp.LapsedItems+2, sp.Lapsed+2)
		}
	})

	t.Run("tabs_match_new_load_restored_tick_from_earlier_load", func(t *testing.T) {
		bV2 := "package b\n\nfunc b0() int {\n\treturn 2\n}\n\n" + filler("b")
		gV2 := hstGen + "func g0() int {\n\treturn 2\n}\n\n" + filler("g")
		_, w, s, root := setup(t, bV2, gV2)

		// L0: tick b0 and g0 so the ledger remembers their ContentIDs as Reviewed.
		var c tickCount
		if err := w.tickSome(append(hstItems(w, "b/b.go"), hstItems(w, "gen/g.go")...), true, &c); err != nil {
			t.Fatal(err)
		}
		hstSettle(w, s)

		// L1: change b0 and g0 to return 22 (new ContentIDs, Open in L1), fold b/b.go.
		bAlt := "package b\n\nfunc b0() int {\n\treturn 22\n}\n\n" + filler("b")
		gAlt := hstGen + "func g0() int {\n\treturn 22\n}\n\n" + filler("g")
		dsd1MergeWrite(t, w, "b/b.go", bAlt)
		dsd1MergeWrite(t, w, "gen/g.go", gAlt)
		loadsL1 := w.ReviewLoads()
		w.Run(s.h, CmdReviewReload)
		s.until("L1 loaded", func() bool {
			return w.ReviewLoads() > loadsL1 && !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.code.doc == w.rv.shown
		})
		ffFold(t, w, s, "b/b.go", true)
		if r := w.rv.shown.Progress().Reviewed; r != 0 {
			t.Fatalf("premise: expected 0 reviewed in L1, got %d", r)
		}

		// L2: restore b0 and g0 to bV2/gV2 (ledger restores Reviewed in L2!) and match open tabs to L2.
		oldDoc := w.rv.shown
		_, release := p10finHoldReloads(t)
		dsd1MergeWrite(t, w, "b/b.go", bV2)
		dsd1MergeWrite(t, w, "gen/g.go", gV2)
		fcWrite(t, root, "c/c.go", "package c\n\nfunc c0() int {\n\treturn 3\n}\n")
		release()

		triggerSlicedReload(t, w, s, oldDoc)

		// Verify L2 has b0 and g0 ticked (Reviewed == 2) while L1 has 0 Reviewed.
		if got := w.rv.shown.Progress().Reviewed; got != 2 {
			t.Fatalf("premise: expected 2 reviewed in L2 (b0+g0 restored), got %d", got)
		}
		p := w.progressNow()
		sum := w.Summary()
		cov, _ := w.coverage()
		t.Logf("STANDDOWN tabs_match_new_load_restored_tick_from_earlier_load: Reviewed=%d Open=%d LapsedItems=%d Lapsed=%d Total=%d Done=%v Summary={Reviewed:%d Lapsed:%d Total:%d} cov=%q",
			p.Reviewed, p.Unreviewed+p.LapsedItems, p.LapsedItems, p.Lapsed, p.Total, p.Done(), sum.Reviewed, sum.Lapsed, sum.Total, cov)
		if p.LapsedItems > 0 || p.Lapsed > 0 {
			t.Errorf("FALSE RED (more than base 0): LapsedItems=%d Lapsed=%d while folded b0 and hidden g0 tabs match new load L2", p.LapsedItems, p.Lapsed)
		}
	})
}
