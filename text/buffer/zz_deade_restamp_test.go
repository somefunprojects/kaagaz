package buffer

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// TestZZDeadERestampLagUnderScroll: a review open on one file (m focus
// markers, one per hunk, as composite.NewExcerpt adds them) while an agent
// streams small edits into it and the person scrolls: the view's scroll
// anchor is removed and re-added (view/editor.go placeAnchor) every few
// hundred edits. Every frame finds each focus by ID (composite.Focuses),
// walking the log from the marker's stamp, so how far stamps lag the head
// is the per-frame cost on the UI goroutine.
//
// Before the dead-code pass (editor 6370abcc) a re-stamp took O(m log m)
// and usually finished before the next scroll: the lag stayed near
// 2*restampEvery (8105) in about half the runs; the other half a scroll
// still discarded it (a pre-existing race; this test fails ~3/6 there).
// Now a re-stamp maps every marker
// through the log, takes long enough that a scroll lands during it, and
// WithStamps then throws it away: the stamps are never renewed and every
// frame walks the whole log (measured 19901 of 20000 entries, and growing
// with the session).
func TestZZDeadERestampLagUnderScroll(t *testing.T) {
	const m, edits, scrollEvery = 100, 20000, 200
	line := strings.Repeat("abcdefghij", 7) + "\n"
	b := New(rope.FromString(strings.Repeat(line, m+10)), Options{})
	ids := make([]marker.ID, m)
	for i := range m {
		mk, err := b.AddMarker(marker.Spec{Start: i * len(line), End: i*len(line) + 20, Layer: 77, OnDelete: marker.Collapse})
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = mk.ID
	}
	anchor, _ := b.AddMarker(marker.Spec{Layer: 200, Stick: marker.GrowsAfter})
	var maxLag Rev
	for i := range edits {
		s := b.Snapshot()
		at := s.Text().Len() - 1 // far from every focus
		cs, _ := change.New(s.Text().Len(), change.Replace{Start: at, End: at, Text: "y"})
		if _, err := b.Apply(Tx{Actor: 2, Base: s.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		if i%scrollEvery == 0 {
			b.RemoveMarker(anchor.ID)
			anchor, _ = b.AddMarker(marker.Spec{Start: i % 50, End: i % 50, Layer: 200, Stick: marker.GrowsAfter})
		}
		if i%100 == 0 {
			h := b.Snapshot()
			if rev, _, ok := h.Markers().Stamp(ids[0]); ok {
				maxLag = max(maxLag, h.Rev()-Rev(rev))
			}
		}
	}
	// let a running re-stamp finish
	for deadline := time.Now().Add(20 * time.Second); b.restamping.Load() && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	h := b.Snapshot()
	rev, _, _ := h.Markers().Stamp(ids[0])
	end := h.Rev() - Rev(rev)
	if limit := Rev(3 * restampEvery); maxLag > limit || end > limit {
		t.Errorf("focus stamps lag the head by up to %d entries (%d once edits stop), want <= %d: every frame's Focuses walks that much log per marker",
			maxLag, end, limit)
	}
}
