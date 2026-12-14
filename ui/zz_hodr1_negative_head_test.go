package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZHodr1NegativeHeadOnSlicedReload pins the t3/head-one-doc-reload promise
// during a sliced reload build (w.rv.shown is the new load L2 while the painted
// composite cur.Doc is still the old load L1, L1.Ledger != L2.Ledger):
//
// In reviewdoc.Progress (review/reviewdoc/build.go):
//
//	Total  == Reviewed + Unreviewed + LapsedItems + Unmarkable
//	Open   == Unreviewed + LapsedItems   (as claim.Marks renders it in Coverage)
//	Lapsed == LapsedOnItems + LapsedListed
//	Done() == Complete && !Torn && !Stale && NotExamined == 0 && Reviewed == Total
//
// Every count in w.progressNow() and w.Summary() must be counted against ONE
// document (w.rv.shown):
//   - Reviewed >= 0, Unreviewed >= 0, LapsedItems >= 0, Lapsed >= 0
//   - Reviewed + Unreviewed + LapsedItems + Unmarkable == Total
//   - Reviewed + LapsedItems <= sp.Reviewed + sp.LapsedItems (where sp = w.rv.shown.Progress();
//     a live lapse moves an item from sp.Reviewed into LapsedItems, so their sum is conserved
//     and cannot exceed the shown document's own Reviewed + LapsedItems)
//   - Summary matches progressNow() and has Reviewed >= 0, Lapsed >= 0.
//
// Today on editor, lapsedShown() returns ok=false when cur.Doc.Ledger != w.rv.shown.Ledger,
// and progressNow() falls back to cur.ReviewedDrifted() (from L1) subtracted from L2's
// Reviewed and added to L2's LapsedItems/Lapsed, double-counting lapses L2 already took
// and driving Reviewed negative.
func TestZZHodr1NegativeHeadOnSlicedReload(t *testing.T) {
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

	setup := func(t *testing.T, bInit, gInit string) (*Workspace, *surface, string) {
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
		return w, s, root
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

	assertHeadOneDoc := func(t *testing.T, w *Workspace, label string) {
		t.Helper()
		sp := w.rv.shown.Progress()
		p := w.progressNow()
		sum := w.Summary()
		cov, _ := w.coverage()
		cur := w.ReviewComposite()
		open := p.Unreviewed + p.LapsedItems

		t.Logf("%s: shownProg={Rev:%d Unrev:%d LapsedItems:%d Lapsed:%d Unmark:%d Total:%d} progressNow={Reviewed:%d Open:%d Unreviewed:%d LapsedItems:%d Lapsed:%d Unmark:%d Total:%d Done:%v} Summary={Reviewed:%d Lapsed:%d Total:%d} curDrifted=%d cov=%q",
			label,
			sp.Reviewed, sp.Unreviewed, sp.LapsedItems, sp.Lapsed, sp.Unmarkable, sp.Total,
			p.Reviewed, open, p.Unreviewed, p.LapsedItems, p.Lapsed, p.Unmarkable, p.Total, p.Done(),
			sum.Reviewed, sum.Lapsed, sum.Total, cur.ReviewedDrifted(), cov)

		if p.Reviewed < 0 {
			t.Errorf("%s: progressNow().Reviewed = %d (< 0); cov=%q", label, p.Reviewed, cov)
		}
		if p.Unreviewed < 0 {
			t.Errorf("%s: progressNow().Unreviewed = %d (< 0)", label, p.Unreviewed)
		}
		if p.LapsedItems < 0 {
			t.Errorf("%s: progressNow().LapsedItems = %d (< 0)", label, p.LapsedItems)
		}
		if p.Lapsed < 0 {
			t.Errorf("%s: progressNow().Lapsed = %d (< 0)", label, p.Lapsed)
		}
		if open < 0 {
			t.Errorf("%s: progressNow Open (Unreviewed+LapsedItems) = %d (< 0)", label, open)
		}
		if p.Unmarkable == 0 && p.Reviewed+p.Unreviewed+p.LapsedItems != p.Total {
			t.Errorf("%s: Reviewed(%d) + Unreviewed(%d) + LapsedItems(%d) = %d != Total(%d)",
				label, p.Reviewed, p.Unreviewed, p.LapsedItems, p.Reviewed+p.Unreviewed+p.LapsedItems, p.Total)
		}
		if p.Reviewed+p.Unreviewed+p.LapsedItems+p.Unmarkable != p.Total {
			t.Errorf("%s: Reviewed(%d) + Unreviewed(%d) + LapsedItems(%d) + Unmarkable(%d) != Total(%d)",
				label, p.Reviewed, p.Unreviewed, p.LapsedItems, p.Unmarkable, p.Total)
		}
		if p.Reviewed+p.LapsedItems > sp.Reviewed+sp.LapsedItems {
			t.Errorf("%s: Reviewed(%d) + LapsedItems(%d) = %d > shown.Progress().Reviewed(%d) + LapsedItems(%d) = %d (double-counted lapses)",
				label, p.Reviewed, p.LapsedItems, p.Reviewed+p.LapsedItems, sp.Reviewed, sp.LapsedItems, sp.Reviewed+sp.LapsedItems)
		}
		if p.LapsedItems > sp.Reviewed+sp.LapsedItems {
			t.Errorf("%s: LapsedItems(%d) > shown.Reviewed(%d) + shown.LapsedItems(%d)", label, p.LapsedItems, sp.Reviewed, sp.LapsedItems)
		}
		if sum.Reviewed < 0 || sum.Lapsed < 0 {
			t.Errorf("%s: Summary has negative count: %+v", label, sum)
		}
		if sum.Reviewed != p.Reviewed || sum.Total != p.Total || sum.Lapsed != p.Lapsed || sum.Complete != p.Complete {
			t.Errorf("%s: Summary %+v disagrees with progressNow %+v", label, sum, p)
		}
		if p.Done() && p.Reviewed != p.Total {
			t.Errorf("%s: progressNow().Done() is true with Reviewed=%d != Total=%d", label, p.Reviewed, p.Total)
		}
	}

	t.Run("folded_and_hidden_lapsed_in_new_load", func(t *testing.T) {
		bV2 := "package b\n\nfunc b0() int {\n\treturn 2\n}\n\n" + filler("b")
		gV2 := hstGen + "func g0() int {\n\treturn 2\n}\n\n" + filler("g")
		w, s, root := setup(t, bV2, gV2)

		var c tickCount
		if err := w.tickSome(append(hstItems(w, "b/b.go"), hstItems(w, "gen/g.go")...), true, &c); err != nil {
			t.Fatal(err)
		}
		hstSettle(w, s)
		ffFold(t, w, s, "b/b.go", true)
		if r := w.rv.shown.Progress().Reviewed; r != 2 {
			t.Fatalf("premise: expected 2 reviewed before reload, got %d", r)
		}

		// Modify b0 and g0 (plus c/c.go) so L2 lapses both ticks while L1 is still painted
		// and both open tabs match L2 (differing from L1).
		oldDoc := w.rv.shown
		bV3 := "package b\n\nfunc b0() int {\n\treturn 3\n}\n\n" + filler("b")
		gV3 := hstGen + "func g0() int {\n\treturn 3\n}\n\n" + filler("g")
		_, release := p10finHoldReloads(t)
		dsd1MergeWrite(t, w, "b/b.go", bV3)
		dsd1MergeWrite(t, w, "gen/g.go", gV3)
		fcWrite(t, root, "c/c.go", "package c\n\nfunc c0() int {\n\treturn 3\n}\n")
		release()

		triggerSlicedReload(t, w, s, oldDoc)

		sp := w.rv.shown.Progress()
		if sp.Reviewed != 0 || sp.LapsedItems != 2 {
			t.Fatalf("premise: expected L2 to lapse both items (Reviewed=0 LapsedItems=2), got %+v", sp)
		}
		if cur := w.ReviewComposite(); cur.ReviewedDrifted() < 2 {
			t.Fatalf("premise: expected painted L1 composite to see >=2 drifted items, got %d", cur.ReviewedDrifted())
		}
		assertHeadOneDoc(t, w, "folded_and_hidden_lapsed_in_new_load")
		for f := 0; f < 400; f++ {
			cur := w.ReviewComposite()
			assertHeadOneDoc(t, w, fmt.Sprintf("folded_and_hidden_lapsed_in_new_load frame %d", f))
			if cur.Doc != nil && cur.Doc.Ledger == w.rv.shown.Ledger && !w.codeBuilding() {
				break
			}
			s.frame()
		}
		if w.codeBuilding() || w.ReviewComposite().Doc.Ledger != w.rv.shown.Ledger {
			t.Fatal("folded_and_hidden_lapsed_in_new_load: build did not finish in 400 frames")
		}
	})

	t.Run("live_excerpt_lapsed_in_new_load", func(t *testing.T) {
		bV2 := "package b\n\nfunc b0() int {\n\treturn 2\n}\n\n" + filler("b")
		gV2 := hstGen + "func g0() int {\n\treturn 2\n}\n\n" + filler("g")
		w, s, root := setup(t, bV2, gV2)

		// Leave b/b.go UNFOLDED so b0 is painted as a live excerpt bound to b/b.go's open tab.
		var c tickCount
		if err := w.tickSome(hstItems(w, "b/b.go"), true, &c); err != nil {
			t.Fatal(err)
		}
		hstSettle(w, s)
		if r := w.rv.shown.Progress().Reviewed; r != 1 {
			t.Fatalf("premise: expected 1 reviewed before reload, got %d", r)
		}

		// Modify b0 (and c/c.go): L2 lapses b0's tick while painted L1's live excerpt for b0
		// drifts against the merged tab text.
		oldDoc := w.rv.shown
		bV3 := "package b\n\nfunc b0() int {\n\treturn 3\n}\n\n" + filler("b")
		_, release := p10finHoldReloads(t)
		dsd1MergeWrite(t, w, "b/b.go", bV3)
		fcWrite(t, root, "c/c.go", "package c\n\nfunc c0() int {\n\treturn 3\n}\n")
		release()

		triggerSlicedReload(t, w, s, oldDoc)

		sp := w.rv.shown.Progress()
		if sp.Reviewed != 0 || sp.LapsedItems != 1 {
			t.Fatalf("premise: expected L2 to lapse b0 (Reviewed=0 LapsedItems=1), got %+v", sp)
		}
		if cur := w.ReviewComposite(); len(cur.DriftedItems()) == 0 || cur.ReviewedDrifted() < 1 {
			t.Fatalf("premise: expected painted L1 live excerpt to drift (DriftedItems=%d ReviewedDrifted=%d)",
				len(cur.DriftedItems()), cur.ReviewedDrifted())
		}
		assertHeadOneDoc(t, w, "live_excerpt_lapsed_in_new_load")
		for f := 0; f < 400; f++ {
			cur := w.ReviewComposite()
			assertHeadOneDoc(t, w, fmt.Sprintf("live_excerpt_lapsed_in_new_load frame %d", f))
			if cur.Doc != nil && cur.Doc.Ledger == w.rv.shown.Ledger && !w.codeBuilding() {
				break
			}
			s.frame()
		}
		if w.codeBuilding() || w.ReviewComposite().Doc.Ledger != w.rv.shown.Ledger {
			t.Fatal("live_excerpt_lapsed_in_new_load: build did not finish in 400 frames")
		}
	})
}
