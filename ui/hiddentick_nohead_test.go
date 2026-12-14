package ui

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// An item with no head in the painted snapshot (a hidden section's, a
// folded file's) has no rows of its own, so its lines cannot drift: its
// open tab stands for them (changedFolded), as a folded file's does.

// nhMergeWrite writes text to gen/g.go with reloads held and waits until
// its clean open tab has merged it.
func nhMergeWrite(t *testing.T, w *Workspace, text string) {
	t.Helper()
	tb := w.tabs["gen/g.go"]
	want := sha256.Sum256([]byte(text))
	if err := os.WriteFile(filepath.Join(w.cfg.Root, "gen", "g.go"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(20 * time.Second); ; {
		h, _, ok := tb.doc.SeenAs()
		_, _, mod, _, sure := tb.doc.StampSure()
		if ok && h == want && !mod && sure {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("premise: gen/g.go tab never merged the write (ok=%v mod=%v sure=%v)", ok, mod, sure)
		}
		tb.doc.CheckDisk()
		tb.doc.MergeDisk(view.Agent)
		time.Sleep(5 * time.Millisecond)
	}
}

func nhState(w *Workspace, c reviewdoc.ContentID) reviewdoc.State {
	for _, it := range w.rv.shown.Items {
		if it.Content == c {
			return it.State
		}
	}
	return 255
}

// Show Generated while it is hidden: a sliced build begins; a tick in
// Code meanwhile patches the painted snapshot, which still hides gen/g.go.
// A write merged into gen/g.go's clean tab then: its ticked item counts
// changed, the Generated box is not Done, Done is false, and pressing the
// box neither ticks g.go's open item nor unticks gen/h.go.
func TestHiddenTickNoHeadShowMidBuildPatchedSnapshot(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go tab open", func() bool { return w.tabs["gen/g.go"] != nil })
	g := hstItems(w, "gen/g.go")
	h := hstItems(w, "gen/h.go")
	a := hstItems(w, "a/a.go")
	if len(g) != 2 || len(h) != 1 || len(a) != 1 {
		t.Fatalf("premise: items g=%d h=%d a=%d", len(g), len(h), len(a))
	}
	var c tickCount
	if err := w.tickSome([]*reviewdoc.Item{g[0], h[0]}, true, &c); err != nil { // hidden too, as a section's box
		t.Fatal(err)
	}
	hstSettle(w, s)
	if nhState(w, g[0].Content) != reviewdoc.Reviewed || nhState(w, h[0].Content) != reviewdoc.Reviewed {
		t.Fatalf("premise: g0 and h0 not ticked (%v %v, msg=%q)", nhState(w, g[0].Content), nhState(w, h[0].Content), w.Message())
	}

	prev := codeStep
	codeStep = 150
	defer func() { codeStep = prev }()
	w.hideSection(reviewdoc.SectionGenerated, false)
	if !w.codeBuilding() {
		t.Fatal("premise: showing Generated finished in one slice")
	}
	w.markItem(a[0])
	s.frame()
	snap := w.ReviewComposite()
	if _, shown := snap.Head(g[1].Content); shown {
		t.Fatal("premise: the build landed; no painted snapshot hides gen/g.go")
	}
	_, release := p10finHoldReloads(t)
	defer release()
	nhMergeWrite(t, w, hstGen+"func g0() int {\n\treturn 55\n}\n\nfunc g1() int {\n\treturn 55\n}\n")
	if _, shown := w.ReviewComposite().Head(g[1].Content); shown {
		t.Fatal("premise: the build landed; no painted snapshot hides gen/g.go")
	}

	if !w.changedFolded()[g[0].Content] {
		t.Errorf("changedFolded misses ticked hidden g0 over its changed clean tab")
	}
	if w.progressNow().Done() {
		t.Errorf("FALSE DONE: progressNow().Done() over a changed clean tab of a hidden file")
	}
	if box := sectionBoxOf(t, w, reviewdoc.SectionGenerated); box == view.MarkDone {
		t.Errorf("FALSE MarkDone: the Generated box over a changed clean tab of a hidden file")
	}
	id, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
	w.codeAction(s.h, id, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))
	if nhState(w, g[1].Content) == reviewdoc.Reviewed {
		t.Errorf("FALSE TICK: the Generated box ticked g1 over its changed clean tab (msg=%q)", w.Message())
	}
	if nhState(w, h[0].Content) != reviewdoc.Reviewed {
		t.Errorf("the Generated box unticked clean h0 (msg=%q)", w.Message())
	}
}

// A ticked item of a hidden file whose clean tab merges a write shows
// lapsed: Done false, the Generated box open, ReviewedDrifted 1.
func TestHiddenTickNoHeadTickedHiddenWriteLapses(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go tab open", func() bool { return w.tabs["gen/g.go"] != nil })
	hstTickA(w, s)
	hstPress(t, w, s, false)
	if !w.progressNow().Done() {
		t.Fatalf("premise: not Done after ticking Generated (open %v)", hstOpen(w))
	}
	painted := w.ReviewComposite().Doc
	_, release := p10finHoldReloads(t)
	defer release()
	nhMergeWrite(t, w, hstGen+"func g0() int {\n\treturn 66\n}\n\nfunc g1() int {\n\treturn 66\n}\n")
	for range 3 {
		s.frame()
	}
	if w.ReviewComposite().Doc != painted {
		t.Fatal("premise: the held reload was painted")
	}
	if w.progressNow().Done() {
		t.Errorf("FALSE DONE: Done over a write merged into hidden gen/g.go's tab")
	}
	if box := sectionBoxOf(t, w, reviewdoc.SectionGenerated); box == view.MarkDone {
		t.Errorf("FALSE MarkDone: the Generated box over a write merged into hidden gen/g.go's tab")
	}
	if n := w.ReviewComposite().ReviewedDrifted(); n != 2 {
		t.Errorf("ReviewedDrifted = %d, want 2 (gen/g.go's two ticked items)", n)
	}
	// a hidden file with no open tab is ticked on the loaded bytes (R121):
	// gen/h.go stays ticked
	if c := hstItems(w, "gen/h.go")[0].Content; w.changedFolded()[c] {
		t.Errorf("gen/h.go, hidden with no tab, counted changed")
	}
}

// A review with nothing hidden and nothing folded: every item has a head
// (the invariant changedFolded rests on), and per typed key the lookups
// and whole-buffer hashes changedFolded makes. Logged: the numbers the
// row reports; bounded: lookups by 2 a computation per item of the open
// tabs, hashes none (no hidden item, no zero-text item).
func TestHiddenTickNoHeadCostPerKey(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	w.hideSection(reviewdoc.SectionBinary, false)
	hstShow(t, w, s, true)
	if w.rv.hide != 0 || w.ReviewComposite().FilesFolded() != 0 {
		t.Fatalf("premise: hide=%v folded=%d", w.rv.hide, w.ReviewComposite().FilesFolded())
	}
	snap := w.ReviewComposite()
	for _, it := range snap.Doc.Items {
		_, head := snap.Head(it.Content)
		_, folded := snap.FoldedHead(it.Content)
		if !head && !folded {
			t.Errorf("item %v of %s has no head with nothing hidden or folded", it.Content, it.Header.Title)
		}
	}
	for _, p := range []string{"gen/g.go", "a/a.go"} {
		if err := w.Open(s.h, p, nil); err != nil {
			t.Fatal(err)
		}
	}
	s.until("tabs open", func() bool { return w.tabs["gen/g.go"] != nil && w.tabs["a/a.go"] != nil })
	tabItems := 0
	for name := range w.tabs {
		tabItems += len(w.rv.byName[w.ReviewComposite().Doc.Ledger][name])
	}
	w.setFocus(s.h, paneLeft)
	s.until("a/a.go active", func() bool { return w.cur != nil && w.cur.path == "a/a.go" })
	if err := s.driver().GoTo("func a0"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		s.frame()
	}

	nhCountLooks(t)
	computes := 0
	was := changedFoldedDecided
	changedFoldedDecided = func() { computes++ }
	defer func() { changedFoldedDecided = was }()
	hashed := map[*tab]buffer.Rev{}
	for tb := range w.tabSet() {
		hashed[tb] = tb.sum.rev
	}
	const keys = 20
	looks0, hashes := changedFoldedLooks, 0
	for range keys {
		s.driver().Type("x")
		for range 2 {
			s.frame()
		}
		for tb := range w.tabSet() {
			if tb.sum.ok && tb.doc != nil && tb.sum.rev == tb.doc.Buf.Snapshot().Rev() && hashed[tb] != tb.sum.rev {
				hashed[tb] = tb.sum.rev
				hashes++
			}
		}
	}
	looks := changedFoldedLooks - looks0
	tabItems = max(tabItems, hstTabItems(w)) // a tab of the rig's may come in after the first count
	t.Logf("COST per typed key (%d keys, %d items in open tabs): computations %.2f, lookups %.2f, hashes %.2f",
		keys, tabItems, float64(computes)/keys, float64(looks)/keys, float64(hashes)/keys)
	if looks > 2*tabItems*computes {
		t.Errorf("lookups %d over %d computations: more than 2 per item of the open tabs (%d)", looks, computes, tabItems)
	}
	if hashes != 0 {
		t.Errorf("%d whole-buffer hashes over %d keys, want none", hashes, keys)
	}
}

// hstTabItems is how many of the painted load's items the open tabs hold.
func hstTabItems(w *Workspace) (n int) {
	for name := range w.tabs {
		n += len(w.rv.byName[w.ReviewComposite().Doc.Ledger][name])
	}
	return n
}

// tabSet is the open tabs, each once.
func (w *Workspace) tabSet() map[*tab]bool {
	out := map[*tab]bool{}
	for _, tb := range w.tabs {
		if tb != nil {
			out[tb] = true
		}
	}
	return out
}

// changedFoldedLooks is what changedFoldedLook counted since nhCountLooks.
var changedFoldedLooks int

// nhCountLooks counts computeChangedFolded's lookups until the test ends
// (one workspace's goroutine: the hook is not set in a test that runs two).
func nhCountLooks(t *testing.T) {
	was := changedFoldedLook
	changedFoldedLook = func() { changedFoldedLooks++ }
	t.Cleanup(func() { changedFoldedLook = was })
}
