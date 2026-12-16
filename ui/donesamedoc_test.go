package ui

import (
	"strconv"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// While a build is in flight on the load painted (progressNow), a tick the
// painted document does not hold yet counts lapsed over a changed tab; the
// rest is as the painted snapshot says.

// dsShowMidBuild shows Generated with the build sliced, so it stays in
// flight: the painted snapshot still hides gen/g.go.
func dsShowMidBuild(t *testing.T, w *Workspace) {
	t.Helper()
	prev := codeStep
	codeStep = 50
	t.Cleanup(func() { codeStep = prev })
	w.hideSection(reviewdoc.SectionGenerated, false)
	if !w.codeBuilding() {
		t.Fatal("premise: showing Generated finished in one slice")
	}
}

// dsMidBuild checks the build is still in flight on the load painted.
func dsMidBuild(t *testing.T, w *Workspace) {
	t.Helper()
	cur := w.ReviewComposite()
	if !w.codeBuilding() || cur.Doc == w.rv.shown || cur.Doc.Ledger != w.rv.shown.Ledger {
		t.Fatalf("premise: no build in flight on the load painted (building=%v same doc=%v)", w.codeBuilding(), cur.Doc == w.rv.shown)
	}
}

// dsEdit types an unsaved edit into gen/g.go's tab, in both items' bodies.
func dsEdit(t *testing.T, w *Workspace) {
	t.Helper()
	tb := w.tabs["gen/g.go"]
	bs := tb.doc.Buf.Snapshot()
	cs, err := change.New(bs.Text().Len(), change.Replace{Start: 0, End: 0, Text: "// unsaved\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

func dsPressGenerated(t *testing.T, w *Workspace, s *surface) {
	t.Helper()
	id, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
	w.codeAction(s.h, id, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))
}

func dsOpenG(t *testing.T, w *Workspace, s *surface) {
	t.Helper()
	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go tab open", func() bool { return w.tabs["gen/g.go"] != nil })
}

// No false red: ticked mid-build, the tab as the load read it: Done, nothing lapsed.
func TestDoneSameDocTabAsLoadedNotSubtracted(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	dsOpenG(t, w, s)
	hstTickA(w, s)
	dsShowMidBuild(t, w)
	dsPressGenerated(t, w, s)
	dsMidBuild(t, w)
	if !w.rv.shown.Progress().Done() {
		t.Fatalf("premise: the box press did not tick every item (open %v)", hstOpen(w))
	}
	if p := w.progressNow(); !p.Done() || p.Lapsed != 0 || p.LapsedItems != 0 {
		t.Errorf("FALSE RED: mid-build, tabs as loaded: Done=%v Lapsed=%d LapsedItems=%d", p.Done(), p.Lapsed, p.LapsedItems)
	}
}

// g0 ticked before the build (the painted document holds it), g1 ticked
// during it, then the tab changes: g0 counted by the painted snapshot, g1
// by progressNow, each once.
func TestDoneSameDocNoDoubleCount(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	dsOpenG(t, w, s)
	hstTickA(w, s)
	var c tickCount // g0 ticked while hidden, painted; g1 and h0 left open
	if err := w.tickSome(hstItems(w, "gen/g.go")[:1], true, &c); err != nil {
		t.Fatal(err)
	}
	hstSettle(w, s)
	dsShowMidBuild(t, w)
	dsPressGenerated(t, w, s) // ticks g1 and h0 mid-build: the painted doc is not the shown one
	dsEdit(t, w)
	dsMidBuild(t, w)
	if !w.rv.shown.Progress().Done() {
		t.Fatalf("premise: not every item ticked (open %v)", hstOpen(w))
	}
	p := w.progressNow()
	if p.Done() {
		t.Errorf("FALSE DONE over an unsaved edit in gen/g.go mid-build")
	}
	if p.LapsedItems != 2 {
		t.Errorf("LapsedItems = %d, want 2 (g0 by the painted snapshot, g1 mid-build, once each)", p.LapsedItems)
	}
	if want := w.rv.shown.Progress().Reviewed - 2; p.Reviewed != want {
		t.Errorf("Reviewed = %d, want %d", p.Reviewed, want)
	}
}

// Hide, not show, mid-build: Generated shown and its g.go ticked during
// the hide's build, then the tab changes: Done and the lapsed count
// mid-build are the landed build's (one document says both), and an edit
// in g0's own lines is never Done. (Restated: it wanted 2 lapsed over a
// line-1 edit, true only while a faulty patch hid gen/g.go in the painted
// composite; R121 lapses a shown item by its own lines.)
func TestDoneSameDocHideMidBuild(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	dsOpenG(t, w, s)
	hstTickA(w, s)
	hstShow(t, w, s, true)
	prev := codeStep
	codeStep = 50
	defer func() { codeStep = prev }()
	w.hideSection(reviewdoc.SectionGenerated, true)
	if !w.codeBuilding() {
		t.Fatal("premise: hiding Generated finished in one slice")
	}
	var c tickCount
	if err := w.tickSome(append(hstItems(w, "gen/g.go"), hstItems(w, "gen/h.go")...), true, &c); err != nil {
		t.Fatal(err)
	}
	if !w.rv.shown.Progress().Done() {
		t.Fatalf("premise: not every item ticked (open %v)", hstOpen(w))
	}
	if !w.codeBuilding() {
		t.Fatal("premise: the hide's build already landed")
	}
	dsEdit(t, w)
	dwEditBody(t, w)
	mid := w.progressNow()
	if mid.Done() || mid.LapsedItems != 1 {
		t.Errorf("hide mid-build, unsaved edit in ticked g0's lines: Done=%v LapsedItems=%d, want not Done and 1 (painted doc is shown: %v)",
			mid.Done(), mid.LapsedItems, w.ReviewComposite().Doc == w.rv.shown)
	}
	codeStep = prev
	s.until("the hide's build landed", func() bool { return !w.codeBuilding() && w.ReviewComposite().Doc == w.rv.shown })
	for range 3 {
		s.frame()
	}
	if landed := w.progressNow(); landed.Done() != mid.Done() || landed.LapsedItems != mid.LapsedItems || landed.Reviewed != mid.Reviewed {
		t.Errorf("mid-build %+v, landed %+v: Done and the counts differ between the window and the landed build", mid, landed)
	}
}

// A tick whose patch was applied: the painted document is the shown one and
// the count is the painted snapshot's alone (gen/g.go shown by its unsaved
// edit, which is above its items' lines: no drift, as before).
func TestDoneSameDocPatchAppliedCountsAsBefore(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	dsOpenG(t, w, s)
	hstTickA(w, s)
	hstPress(t, w, s, false)
	dsEdit(t, w)
	for range 2 {
		s.frame()
	}
	if w.codeBuilding() {
		s.until("built", func() bool { return !w.codeBuilding() && w.ReviewComposite().Doc == w.rv.shown })
	}
	cur := w.ReviewComposite()
	if cur.Doc != w.rv.shown {
		t.Fatal("premise: the painted document is not the shown one")
	}
	p, base := w.progressNow(), w.rv.shown.Progress()
	if n := cur.ReviewedDrifted(); p.LapsedItems != base.LapsedItems+n || p.Reviewed != base.Reviewed-n {
		t.Errorf("painted doc is shown: progressNow %+v, want the shown progress less ReviewedDrifted %d", p, n)
	}
}

// An untick mid-build, the tab changed: the painted document still holds
// the tick, but the count is the shown document's: g0 open, g1 lapsed, the
// rest reviewed (the true count), and Done is false: g0 is open.
func TestDoneSameDocUntickMidBuildNeverFalseDone(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	dsOpenG(t, w, s)
	hstTickA(w, s)
	hstPress(t, w, s, false)
	dsShowMidBuild(t, w)
	g0 := hstItems(w, "gen/g.go")[0]
	w.markItem(g0) // unticks: ticked
	dsMidBuild(t, w)
	for _, it := range hstItems(w, "gen/g.go") {
		if it.Content == g0.Content && it.State == reviewdoc.Reviewed {
			t.Fatal("premise: g0 still ticked")
		}
	}
	dsEdit(t, w)
	dsMidBuild(t, w)
	p, shown := w.progressNow(), w.rv.shown.Progress()
	t.Logf("untick mid-build: shown Reviewed=%d Total=%d; progressNow Reviewed=%d LapsedItems=%d Lapsed=%d", shown.Reviewed, shown.Total, p.Reviewed, p.LapsedItems, p.Lapsed)
	if p.Done() {
		t.Errorf("FALSE DONE after an untick mid-build")
	}
	if p.Reviewed != shown.Reviewed-1 || p.LapsedItems != shown.LapsedItems+1 { // g1 alone lapsed
		t.Errorf("Reviewed %d LapsedItems %d, want %d and %d: only g1 (ticked, tab changed) lapsed", p.Reviewed, p.LapsedItems, shown.Reviewed-1, shown.LapsedItems+1)
	}
}

// Cost of one progressNow call while a build is in flight on the load
// painted, with ticks the painted document lacks and a changed tab: once
// the frame's changedFolded is cached, a call computes nothing again and
// hashes nothing; the first call after a change computes it once, as
// ReviewedDrifted did before.
func TestDoneSameDocCostPerCall(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	dsOpenG(t, w, s)
	hstTickA(w, s)
	dsShowMidBuild(t, w)
	dsPressGenerated(t, w, s)
	dsEdit(t, w)
	dsMidBuild(t, w)
	nhCountLooks(t)
	computes := 0
	was := changedFoldedDecided
	changedFoldedDecided = func() { computes++ }
	defer func() { changedFoldedDecided = was }()
	tb := w.tabs["gen/g.go"]
	hashedAt := tb.sum.rev
	cold0 := changedFoldedLooks
	w.progressNow()
	cold, coldComputes := changedFoldedLooks-cold0, computes
	warm0 := changedFoldedLooks
	w.progressNow()
	warm, warmComputes := changedFoldedLooks-warm0, computes-coldComputes
	hashes := 0
	if tb.sum.ok && tb.sum.rev != hashedAt {
		hashes = 1
	}
	t.Logf("COST progressNow mid-build: first call %d computations, %d lookups; next call %d computations, %d lookups; gen/g.go hashed %d time(s) at its new revision", coldComputes, cold, warmComputes, warm, hashes)
	if warmComputes != 0 || warm != 0 {
		t.Errorf("a second progressNow call computed again: %d computations, %d lookups", warmComputes, warm)
	}
	if coldComputes > 1 {
		t.Errorf("one progressNow call computed changedFolded %d times", coldComputes)
	}
}
