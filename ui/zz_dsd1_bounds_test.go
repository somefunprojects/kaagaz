package ui

import (
	"strings"
	"testing"
)

// Untick mid-build over a changed tab when the unticked items are the only
// reviewed items: cur.ReviewedDrifted() counts them from cur.Doc while
// w.rv.shown.Progress().Reviewed is 0, driving p.Reviewed NEGATIVE (-2) and
// open (Unreviewed + LapsedItems) ABOVE p.Total (6 open of 4 total).
func TestZZDsd1UntickMidBuildNegativeReviewedAndOverTotalOpen(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	dsd1OpenG(t, w, s)

	// Tick ONLY gen/g.go's two items before the build (a/a.go and gen/h.go stay Open).
	var c tickCount
	if err := w.tickSome(hstItems(w, "gen/g.go"), true, &c); err != nil {
		t.Fatal(err)
	}
	hstSettle(w, s)
	if got := w.rv.shown.Progress().Reviewed; got != 2 {
		t.Fatalf("premise: expected 2 reviewed before build, got %d", got)
	}

	dsd1ShowMidBuild(t, w)

	// Untick both g0 and g1 mid-build (patch refused; w.rv.shown now has 0 reviewed).
	var uc tickCount
	if err := w.untickSome(hstItems(w, "gen/g.go"), &uc); err != nil {
		t.Fatal(err)
	}
	dsd1MidBuild(t, w)
	if got := w.rv.shown.Progress().Reviewed; got != 0 {
		t.Fatalf("premise: expected 0 reviewed after untick, got %d", got)
	}

	// Edit gen/g.go mid-build.
	dsd1EditG(t, w)
	dsd1MidBuild(t, w)

	p := w.progressNow()
	cov, _ := w.coverage()
	counts, _ := w.coverageCounts()
	sum := w.Summary()
	t.Logf("progressNow=%+v coverage=%q counts=%q summary=%+v", p, cov, counts, sum)

	if p.Reviewed < 0 {
		t.Errorf("p.Reviewed went negative: %d (coverage=%q summary.Reviewed=%d)", p.Reviewed, cov, sum.Reviewed)
	}
	if open := p.Unreviewed + p.LapsedItems; open > p.Total {
		t.Errorf("open count (%d = Unreviewed %d + LapsedItems %d) exceeds Total (%d): counts=%q",
			open, p.Unreviewed, p.LapsedItems, p.Total, counts)
	}
	if strings.Contains(cov, "-") {
		t.Errorf("coverage header displays negative count: %q", cov)
	}
}

// Nil ledger on both painted and shown docs: d.Ledger == w.rv.shown.Ledger
// evaluates nil == nil -> true, enters the mid-build loop, and because
// w.rv.byName[nil] is absent (!named), changedFoldedList() returns every shut
// item even with NO open tabs -> FALSE RED!
func TestZZDsd1NilLedgerFalseRed(t *testing.T) {
	l, _ := hstRig(t)
	w := l.W
	// Close all tabs (keep only open.txt which is not in the review).
	if w.tabs["gen/g.go"] != nil {
		t.Fatal("premise: gen/g.go unexpectedly open")
	}

	// Mark all items Reviewed while settled, then construct two separate
	// nil-ledger docs: d0 (unticked) on the painted snapshot and d1 (ticked)
	// on rv.shown, with NO open review tabs at all.
	d0 := *w.rv.shown
	d0.Ledger = nil
	var c tickCount
	if err := w.tickSome(w.rv.shown.Items, true, &c); err != nil {
		t.Fatal(err)
	}
	d1 := *w.rv.shown
	d1.Ledger = nil

	cur := w.ReviewComposite()
	if cur.Doc == nil {
		t.Fatal("premise: cur.Doc is nil")
	}
	origCurDoc := cur.Doc
	origShown := w.rv.shown
	cur.Doc = &d0
	w.rv.shown = &d1
	defer func() {
		cur.Doc = origCurDoc
		w.rv.shown = origShown
	}()

	p := w.progressNow()
	if p.Lapsed > 0 || p.LapsedItems > 0 || !p.Done() {
		t.Errorf("FALSE RED on nil-ledger docs with NO open review tabs: Done=%v Reviewed=%d/%d LapsedItems=%d Lapsed=%d",
			p.Done(), p.Reviewed, p.Total, p.LapsedItems, p.Lapsed)
	}
}
