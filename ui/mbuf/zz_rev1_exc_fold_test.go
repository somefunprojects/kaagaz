package mbuf

import (
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// Reviewer rev1 of nb-excerpts: folded counts when another excerpt of the
// run grows (its counts move, no new snapshot).

// x2 folded; x1 above it, open, grows down over x2's lines: x2's head says
// the lines x2 would show unfolded now (none left: "shown above"), not the
// count of before the grow.
func TestZZRev1ExcFoldedCountAfterNeighbourGrows(t *testing.T) {
	d := newDisk(map[string]string{"a": lines20()})
	m := New(d)
	defer m.Close()
	m.Set([]Entry{
		{Key: "h1", Head: &view.HeadRow{Kind: view.HeadFile}, Of: "x1"}, nbCode("x1", 2, 5, 0, 0),
		{Key: "h2", Head: &view.HeadRow{Kind: view.HeadFile}, Of: "x2"}, nbCode("x2", 8, 10, 0, 0),
	})
	h2, _ := m.ID("h2")
	m.FoldHead(h2)
	if n := nbLabelOf(m, "h2"); n != 3 {
		t.Fatalf("setup: folded x2 says %d lines, want 3", n)
	}
	x1, _ := m.ID("x1")
	for range 3 {
		m.ExpandItem(x1, false)
	}
	m.Recount()
	doc := d.docs["a"]
	m.FoldHead(h2)
	id, _ := m.ID("x2")
	got := 0
	if f, l, ok := m.Shown(id, doc.Buf.Snapshot()); ok {
		got = l - f + 1
	}
	m.FoldHead(h2)
	if n := nbLabelOf(m, "h2"); n != got {
		t.Fatalf("x1 grew over x2: folded x2 says %d lines, unfolded it shows %d", n, got)
	}
}
