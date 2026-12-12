package mbuf

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// When a neighbouring excerpt on the same file is folded (its head collapsed,
// so none of its lines are shown in the list), lv.edges still includes it in
// lv.same, capping the visible excerpt's count and ExpandEdge step while
// Action(ActBelow) (head ↓) grows past it.
func TestZZXC2FoldedNeighbourBlocksExpandEdge(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&b, "l%d\n", i)
	}
	d := newDisk(map[string]string{"a.go": b.String()})
	m := New(d)
	defer m.Close()
	m.Edges = true

	es := []Entry{
		{Key: "hx", Head: &view.HeadRow{Kind: view.HeadFile, Cells: []view.HeadCell{{Text: "a.go"}}}, Of: "x"},
		code("x", "a.go", 5, 6),
		{Key: "hy", Head: &view.HeadRow{Kind: view.HeadFile, Cells: []view.HeadCell{{Text: "a.go"}}}, Of: "y"},
		code("y", "a.go", 12, 13),
	}
	m.Set(es)

	// Fold the second excerpt y: y is no longer shown.
	hy, ok := m.ID("hy")
	if !ok {
		t.Fatal("premise: no hy")
	}
	m.FoldHead(hy)
	if !m.Folded("y") {
		t.Fatal("premise: y not folded")
	}

	xid := mustID(t, m, "x")
	snap := d.docs["a.go"].Buf.Snapshot()
	var item view.Item
	ms := m.Snapshot()
	for i := 0; i < ms.Len(); i++ {
		if it := ms.Item(i); it.ID == xid {
			item = it
			break
		}
	}
	if item.Text == nil || item.Text.More == nil {
		t.Fatal("premise: x has no More")
	}
	_, below := item.Text.More(snap)
	// Lines 1..40 + trailing empty line (0..40): x shows 4..5, y (folded) is at 11..12.
	// Only 6..10 remain before y (5 lines), even though y is folded and hidden.
	m.ExpandEdge(xid, false)
	_, afterEdge, _ := m.Shown(xid, d.docs["a.go"].Buf.Snapshot())

	if below <= 6 || afterEdge < 12 {
		t.Fatalf("folded neighbour y blocked visible x: x.More below=%d, ExpandEdge stopped at line %d (before folded y at 12)", below, afterEdge+1)
	}
}
