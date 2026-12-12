package mbuf

import (
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// Job B: a head folds what it heads, up to the next head of its rank or
// higher; a group's heading (rank 1) folds its files' heads too. Folded
// items stay built (held, counted) but are Folded, under the head that
// hides them; the head says "⋯ N lines · unfold" (files for a heading) and
// what SetNotes gives it, its chevron first; a box never makes its home in a hidden item;
// Reveal (an undo's) unfolds every head hiding the item; Set keeps the
// folds of heads still in the entries and drops the others.
func TestHeadFoldHidesWhatItHeads(t *testing.T) {
	const ten = "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nl10\n"
	d := newDisk(map[string]string{"a": ten, "b": ten})
	m := New(d)
	defer m.Close()
	head := func(key, text string, rank int) Entry {
		return Entry{Key: key, Rank: rank, Head: &view.HeadRow{Kind: view.HeadFile, Cells: []view.HeadCell{{Text: text}}}}
	}
	es := []Entry{head("g", "Code", 1), head("ha", "a", 0), code("x", "a", 2, 3), code("x2", "a", 7, 7), head("hb", "b", 0), code("y", "b", 5, 5)}
	m.Set(es)
	id := func(k string) view.ItemID { i, _ := m.ID(k); return i }
	item := func(k string) view.Item {
		t.Helper()
		s := m.Snapshot()
		for i := range s.Len() {
			if it := s.Item(i); it.ID == id(k) {
				return it
			}
		}
		t.Fatalf("no item %s", k)
		return view.Item{}
	}
	last := func(k string) string {
		cs := item(k).Head.Cells
		return cs[len(cs)-1].Text
	}
	chev := func(k string) view.HeadCell {
		for _, c := range item(k).Head.Cells {
			if c.Role == view.CellFold {
				return c
			}
		}
		return view.HeadCell{}
	}
	if chev("g").Role != view.CellFold || chev("ha").Text != "fold" || chev("ha").Action != ActFold+"ha" || item("x").Folded {
		t.Fatalf("open: %q %q", last("g"), last("ha"))
	}
	if !m.FoldItem(id("x2")) || !item("x").Folded || !item("x2").Folded || item("y").Folded || item("x").Card != id("ha") {
		t.Fatal("the head over x2 did not fold a's excerpts alone")
	}
	if got := last("ha"); got != "⋯ 3 lines · unfold" {
		t.Fatalf("folded head says %q", got)
	}
	if _, _, _, ok := m.BoxHome("a", d.docs["a"].Buf.Snapshot(), 1, 2); ok {
		t.Fatal("a box's home in a folded excerpt")
	}
	m.SetNotes(map[view.ItemID]string{id("ha"): "unsaved"})
	if cs := item("ha").Head.Cells; cs[len(cs)-2].Text != "unsaved" || cs[len(cs)-2].Role != view.CellSuspicion || chev("ha").Text != "unfold" {
		t.Fatalf("the note: %+v", cs)
	}
	// the group folds over it: its files' heads hidden, the count in files
	m.FoldHead(id("g"))
	if !item("ha").Folded || !item("hb").Folded || !item("y").Folded || last("g") != "⋯ 2 files · unfold" {
		t.Fatalf("group fold: %q", last("g"))
	}
	if m.Hider(id("x")) != id("g") || !m.Folded("x") {
		t.Fatal("the outer fold is x's hider")
	}
	hs := m.Heads()
	if len(hs) != 3 || !hs[0].Folded || hs[0].Hidden || !hs[1].Folded || !hs[1].Hidden || hs[2].Folded || !hs[2].Hidden {
		t.Fatalf("heads: %+v", hs)
	}
	// an undo's reveal of a line of x unfolds both
	if !item("x").Text.Reveal(d.docs["a"].Buf.Snapshot(), 1, 1) || m.Folded("g") || m.Folded("ha") || item("x").Folded {
		t.Fatal("reveal left a fold over x")
	}
	// Set: kept while the head is there, dropped when it is not
	m.FoldHead(id("hb"))
	m.Set(es)
	if !m.Folded("hb") {
		t.Fatal("Set unfolded hb")
	}
	m.Set([]Entry{head("g", "Code", 1), head("ha", "a", 0), code("x", "a", 2, 3)})
	m.Set(es)
	if m.Folded("hb") || item("y").Folded {
		t.Fatal("a head that left the entries came back folded")
	}
	// a head with nothing under it has no fold cell
	m.Set([]Entry{head("ha", "a", 0), head("hb", "b", 0), code("y", "b", 5, 5)})
	if chev("ha").Role == view.CellFold || !m.FoldHead(id("ha")) || item("hb").Folded {
		t.Fatal("an empty head folded")
	}
}
