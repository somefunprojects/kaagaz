package mbuf

import (
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// Out-of-order consecutive excerpts of the same file: the second excerpt
// (lines 2-3) is earlier in the file than the first (lines 8-9). It is not
// shown above, so it must show its own lines, not Hide with "shown above".
func TestZZNeonOutOfOrderExcerptNotHiddenAsShownAbove(t *testing.T) {
	const ten = "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nl10\n"
	d := newDisk(map[string]string{"a": ten})
	m := New(d)
	defer m.Close()
	m.Set([]Entry{
		code("hi", "a", 8, 9),
		code("lo", "a", 2, 3),
	})
	id, ok := m.ID("lo")
	if !ok {
		t.Fatal("missing lo")
	}
	snap := d.docs["a"].Buf.Snapshot()
	s := m.Snapshot()
	var it view.Item
	for i := range s.Len() {
		if s.Item(i).ID == id {
			it = s.Item(i)
		}
	}
	if it.Text == nil {
		t.Fatalf("lo is not a text item: %+v", it)
	}
	w, ok := it.Text.Window(snap)
	if !ok {
		t.Fatal("lo has no window")
	}
	if w.Hide || w.First != 1 || w.Last != 2 {
		t.Fatalf("lo window = %+v, want First=1 Last=2 Hide=false (lines 2-3 are not shown above)", w)
	}
}

// Folding an earlier excerpt hides its lines; the next excerpt of the same
// file must not clip lines as "shown above" when the item above is folded away.
func TestZZNeonFoldedExcerptDoesNotClipNext(t *testing.T) {
	const ten = "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nl10\n"
	d := newDisk(map[string]string{"a": ten})
	m := New(d)
	defer m.Close()
	m.Set([]Entry{
		{Key: "h1", Head: &view.HeadRow{Kind: view.HeadFile}, Of: "x1"},
		code("x1", "a", 2, 5),
		{Key: "h2", Head: &view.HeadRow{Kind: view.HeadFile}, Of: "x2"},
		code("x2", "a", 4, 7),
	})
	h1, _ := m.ID("h1")
	m.FoldHead(h1)

	x2, _ := m.ID("x2")
	snap := d.docs["a"].Buf.Snapshot()
	f, l, ok := m.Shown(x2, snap)
	if !ok || f != 3 || l != 6 {
		t.Fatalf("x2 after folding h1: Shown = (%d, %d, %v), want (3, 6, true)", f, l, ok)
	}
}
