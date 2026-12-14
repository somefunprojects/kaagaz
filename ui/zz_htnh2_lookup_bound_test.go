package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// TestZZHtnh2LookupBoundPerKey checks the per-key cost bound of
// computeChangedFolded via the changedFoldedLook hook directly on a review
// with nothing hidden, nothing folded, and multiple open tabs:
//   - 0 < lookups/key <= 2 * (review items of open tabs) * (computations/key)
//   - whole-buffer hashes/key == 0
func TestZZHtnh2LookupBoundPerKey(t *testing.T) {
	l, s := hstRig(t)
	w := l.W

	w.hideSection(reviewdoc.SectionBinary, false)
	w.hideSection(reviewdoc.SectionTests, false)
	hstShow(t, w, s, true)
	if w.rv.hide != 0 || w.ReviewComposite().FilesFolded() != 0 {
		t.Fatalf("premise: hide=%v folded=%d", w.rv.hide, w.ReviewComposite().FilesFolded())
	}

	for _, p := range []string{"gen/g.go", "gen/h.go", "a/a.go"} {
		if err := w.Open(s.h, p, nil); err != nil {
			t.Fatal(err)
		}
	}
	s.until("tabs open", func() bool {
		return w.tabs["gen/g.go"] != nil && w.tabs["gen/h.go"] != nil && w.tabs["a/a.go"] != nil
	})
	if len(w.tabs) < 2 {
		t.Fatalf("premise: expected >=2 open tabs, got %d", len(w.tabs))
	}

	tabItems := 0
	for name := range w.tabs {
		tabItems += len(w.rv.byName[w.ReviewComposite().Doc.Ledger][name])
	}
	if tabItems == 0 {
		t.Fatal("premise: open tabs hold 0 review items")
	}

	w.setFocus(s.h, paneLeft)
	s.until("a/a.go active", func() bool { return w.cur != nil && w.cur.path == "a/a.go" })
	if err := s.driver().GoTo("func a0"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		s.frame()
	}

	looks := 0
	wasLook := changedFoldedLook
	changedFoldedLook = func() { looks++ }
	t.Cleanup(func() { changedFoldedLook = wasLook })

	computes := 0
	wasDecided := changedFoldedDecided
	changedFoldedDecided = func() { computes++ }
	t.Cleanup(func() { changedFoldedDecided = wasDecided })

	hashed := map[*tab]buffer.Rev{}
	for tb := range w.tabSet() {
		hashed[tb] = tb.sum.rev
	}

	const keys = 20
	hashes := 0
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

	looksPerKey := float64(looks) / keys
	computesPerKey := float64(computes) / keys
	hashesPerKey := float64(hashes) / keys
	boundPerKey := 2 * float64(tabItems) * computesPerKey

	t.Logf("LOOKUP BOUND (%d keys, %d open tabs, %d tabItems): computes=%d (%.2f/key), looks=%d (%.2f/key), bound=%.2f/key, hashes=%d (%.2f/key)",
		keys, len(w.tabs), tabItems, computes, computesPerKey, looks, looksPerKey, boundPerKey, hashes, hashesPerKey)

	if computes <= 0 || looks <= 0 {
		t.Errorf("hook counted nothing: computes=%d looks=%d (want > 0)", computes, looks)
	}
	if looks > 2*tabItems*computes {
		t.Errorf("lookup bound exceeded: looks/key=%.2f > 2 * tabItems(%d) * computes/key(%.2f) = %.2f",
			looksPerKey, tabItems, computesPerKey, boundPerKey)
	}
	if hashes != 0 {
		t.Errorf("whole-buffer hashes/key=%.2f (%d over %d keys), want 0", hashesPerKey, hashes, keys)
	}
}
