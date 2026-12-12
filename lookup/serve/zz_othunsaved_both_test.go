package serve

// Review (other-unsaved): A and B both have x.go unsaved. A feeds ouUnsaved
// (A.Do on line 4, B.Do on line 3), then B feeds ouOther (A.Do on line 5;
// f.ov[x.go].by = hB). Then B closes x.go without saving: Handle.Close sees
// o.by == hB, deletes f.ov[x.go] and sends DidClose to gopls (gopls now reads
// disk ouDisk, where A.Do is on line 3).
//
// A still has x.go unsaved with ouUnsaved (Rev 1). When A next clicks Do in
// a.go: A's feed.sent still matches ouUnsaved, so A does not resend Open;
// f.ov is empty so ans.Others is empty; gopls answers x.go:3 from disk;
// finish stamps h.Fed = 1 (A's own buffer revision, NOT FedMoved). Line 3 of
// A's buffer is "func (B) Do() {}" (Do at the same column), so A's editor
// accepts the hit as fresh in A's buffer and jumps unmarked to B.Do.

import (
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/ui"
)

func TestZZOthUnsavedBothLastFeederCloses(t *testing.T) {
	_, a, b := ouSetup(t)
	snapA := dirtySnap(ouUnsaved) // Rev 1; A.Do on line 4, B.Do on line 3
	snapB := dirtySnap(ouOther)   // Rev 1; A.Do on line 5
	a.bufs = []ui.Unsaved{{Path: "x.go", Text: snapA}}
	a.f.update()
	b.bufs = []ui.Unsaved{{Path: "x.go", Text: snapB}}
	b.f.update() // B fed last: f.ov[x.go].by == hB
	b.bufs = nil
	b.f.update() // B closes x.go: DidClose sent, f.ov[x.go] deleted

	v := a.def(t, "a.go", 3, 13, "Do")
	got := marks(v)
	var fed int64
	if len(v.Groups) > 0 && len(v.Groups[0].Hits) > 0 {
		fed = v.Groups[0].Hits[0].Fed
	}
	if got != "x.go:4 stale" && fed != lookup.FedMoved {
		t.Errorf("after B closed x.go while A still holds ouUnsaved (Rev %d): A got hits %q (Fed=%d), want x.go:4 stale or FedMoved (-1); notes %q",
			snapA.Rev(), got, fed, v.Notes)
	}
}
