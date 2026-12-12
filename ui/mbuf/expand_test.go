package mbuf

import (
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/composite"
)

// Expand, shrink, zoom and fold (note 06 plan, step 6, layer A) change the
// counts or the fold of one excerpt and nothing else: the focus markers are
// the same bytes before and after, the other excerpt's counts do not move,
// a count never goes below zero or past the text's edge, zoom comes back to
// the counts it left. (Changed, job B: an excerpt no longer folds to one
// line; a head folds what it heads, fold_test.go.)
func TestExpandMovesCountsNotMarkers(t *testing.T) {
	const ten = "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nl10\n"
	d := newDisk(map[string]string{"a": ten, "b": ten})
	m := New(d)
	defer m.Close()
	es := []Entry{code("x", "a", 5, 6), code("y", "b", 2, 2)}
	m.Set(es)
	buf := d.docs["a"].Buf
	win := func(k string) view.Window {
		t.Helper()
		id, _ := m.ID(k)
		s := m.Snapshot()
		for i := 0; i < s.Len(); i++ {
			if it := s.Item(i); it.ID == id {
				w, ok := it.Text.Window(it.Text.Doc.Buf.Snapshot())
				if !ok {
					t.Fatalf("%s: no window", k)
				}
				return w
			}
		}
		t.Fatalf("%s: no item", k)
		return view.Window{}
	}
	lines := func(k string, first, last int) {
		t.Helper()
		if w := win(k); w.First != first || w.Last != last || w.Hide {
			t.Fatalf("%s: lines %d-%d (hide %v), want %d-%d", k, w.First, w.Last, w.Hide, first, last)
		}
	}
	x, _ := m.ID("x")
	focus := func() []composite.Focus {
		fs, _ := m.lives["x"].X.Focuses(buf.Snapshot())
		return fs
	}
	f0 := focus()
	yb, ya := m.lives["y"].X.Context()

	lines("x", 4, 5)
	m.ExpandItem(x, true) // a step is GrowStep: past the first line, the start
	lines("x", 0, 5)
	m.ExpandItem(x, true) // no more
	lines("x", 0, 5)
	m.ShrinkItem(x)
	lines("x", 3, 5)       // 4 (cut to the edge) less Step: the shrink shows at once
	m.ExpandItem(x, false) // ten lines and the empty one after the last break
	lines("x", 3, 10)
	m.ShrinkItem(x)
	m.ShrinkItem(x)
	lines("x", 4, 5)
	if b, a := m.lives["x"].X.Context(); b != 0 || a != 0 {
		t.Fatalf("shrunk past the focus: counts %d,%d", b, a)
	}

	// zoom: the whole text, and back to the counts it left
	m.ExpandItem(x, false)
	m.ZoomItem(x)
	lines("x", 0, 10)
	// another writer adds a line at the end: a zoomed excerpt is still whole
	s := buf.Snapshot()
	cs, err := change.New(s.Text().Len(), change.Replace{Start: s.Text().Len(), End: s.Text().Len(), Text: "l11\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buf.Apply(buffer.Tx{Actor: view.Agent, Base: s.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	lines("x", 0, 11)
	m.ZoomItem(x)
	lines("x", 4, 10)

	// (a fold is a head's now: fold_test.go)
	if fs := focus(); !slices.Equal(fs, f0) {
		t.Fatalf("the focus moved: %v -> %v", f0, fs)
	}
	if b, a := m.lives["y"].X.Context(); b != yb || a != ya {
		t.Fatalf("y's counts moved: %d,%d -> %d,%d", yb, ya, b, a)
	}
	// a cell's action is the same as the key
	if !m.Action(ActAbove+"x") || m.Action("mbuf.nothing:x") {
		t.Fatal("Action")
	}
	lines("x", 0, 10)
}
