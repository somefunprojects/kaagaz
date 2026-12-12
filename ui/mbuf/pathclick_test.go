package mbuf

import (
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

func TestFirstCodeOfTargetOfAndEnterPathAction(t *testing.T) {
	const ten = "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nl10\n"
	d := newDisk(map[string]string{"dir/a.go": ten})
	m := New(d)
	defer m.Close()

	es := []Entry{
		{Key: "g", Rank: 1, Head: &view.HeadRow{Kind: view.HeadLane, Cells: []view.HeadCell{{Role: view.CellTitle, Text: "Code"}}}},
		{Key: "ha", Rank: 0, Head: &view.HeadRow{Kind: view.HeadFile, Cells: []view.HeadCell{{Role: view.CellPath, Text: "a.go", Action: ActOpenPath}}}},
		code("x1", "dir/a.go", 3, 4),
		code("x2", "dir/a.go", 8, 9),
		{Key: "hmiss", Rank: 0, Head: &view.HeadRow{Kind: view.HeadFile, Cells: []view.HeadCell{{Role: view.CellPath, Text: "gone.go", Action: ActOpenPath}}}},
		code("xm", "gone.go", 5, 5),
	}
	m.Set(es)

	id := func(k string) view.ItemID {
		v, ok := m.ID(k)
		if !ok {
			t.Fatalf("missing key %q", k)
		}
		return v
	}

	// Multi-hit head (no Entry.Of): FirstCodeOf returns its first code item, even when folded.
	if got, ok := m.FirstCodeOf(id("ha")); !ok || got != id("x1") {
		t.Fatalf("FirstCodeOf(ha) = %v %v, want %v", got, ok, id("x1"))
	}
	m.FoldHead(id("ha"))
	if got, ok := m.FirstCodeOf(id("ha")); !ok || got != id("x1") {
		t.Fatalf("FirstCodeOf(folded ha) = %v %v, want %v", got, ok, id("x1"))
	}

	// Missing/deleted file entry: TargetOf still reports path and 1-based first line.
	xm, ok := m.FirstCodeOf(id("hmiss"))
	if !ok || xm != id("xm") {
		t.Fatalf("FirstCodeOf(hmiss) = %v %v, want %v", xm, ok, id("xm"))
	}
	if p, ln, ok := m.TargetOf(xm); !ok || p != "gone.go" || ln != 5 {
		t.Fatalf("TargetOf(xm) = %q %d %v, want gone.go 5 true", p, ln, ok)
	}

	// Enter puts ActOpenPath on CellDir and CellPath of the entered file header.
	if _, ok := m.Enter(id("x1")); !ok {
		t.Fatal("Enter(x1) failed")
	}
	snap := m.Snapshot()
	if snap.Len() < 1 || snap.Item(0).Head == nil {
		t.Fatal("entered snapshot has no header")
	}
	var sawDir, sawBase bool
	for _, c := range snap.Item(0).Head.Cells {
		if c.Role == view.CellDir && c.Action == ActOpenPath {
			sawDir = true
		}
		if c.Role == view.CellPath && c.Action == ActOpenPath {
			sawBase = true
		}
	}
	if !sawDir || !sawBase {
		t.Errorf("entered head cells missing ActOpenPath: dir=%v base=%v cells=%+v", sawDir, sawBase, snap.Item(0).Head.Cells)
	}
}
