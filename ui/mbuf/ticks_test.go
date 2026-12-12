package mbuf

import (
	"testing"

	"github.com/somefunprojects/kaagaz/view/decor"
)

// A search's hit is ticked in the scrollbar's lane (decor.TickFind) and
// painted nothing else: each live excerpt's focuses.
func TestExcerptHitsTickInTheLane(t *testing.T) {
	d := newDisk(map[string]string{"a": five})
	m := New(d)
	defer m.Close()
	m.Set([]Entry{code("x", "a", 3, 3)})
	it := m.Snapshot().Item(m.Snapshot().Len() - 1)
	if it.Text == nil || it.Text.Decor == nil {
		t.Fatalf("the excerpt has no decor: %+v", it.Text)
	}
	snap := it.Text.Doc.Buf.Snapshot()
	ds := it.Text.Decor(snap, 0, snap.Text().Len())
	if len(ds) != 1 || ds[0].Tick != decor.TickFind || ds[0].Bg != 0 || ds[0].LineBg != 0 || ds[0].Bar != 0 {
		t.Fatalf("decor %+v, want one find tick painting nothing", ds)
	}
	if line := snap.Text().OffsetToPoint(ds[0].From).Line; line != 2 {
		t.Fatalf("the hit's tick is on line %d, want 2 (the third)", line+1)
	}
}
