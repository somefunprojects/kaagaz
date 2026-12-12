package mbuf

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// edgeTexts is the edge counts of m's live text items, in order, as their
// expand controls say them ("↑ 29", "↓ 8"; none for a side with nothing
// left).
func edgeTexts(m *MB) []string {
	var out []string
	s := m.Snapshot()
	for i := 0; i < s.Len(); i++ {
		it := s.Item(i)
		if it.Kind != view.TextWindow || it.Text == nil || it.Text.More == nil {
			continue
		}
		a, b := it.Text.More(it.Text.Doc.Buf.Snapshot())
		if a > 0 {
			out = append(out, fmt.Sprintf("↑ %d", a))
		}
		if b > 0 {
			out = append(out, fmt.Sprintf("↓ %d", b))
		}
	}
	return out
}

// FASTLANE 2, as the expand control has it (piece 9; were edge rows): an
// excerpt's edge counts say how many lines remain that way, up to the
// file's edge or to the next excerpt of the same file; a press grows by a
// step or by what remains; a side with nothing left counts none; the counts
// follow another writer's edit at the next Recount, which keeps them in
// place (no build); no rows of their own.
func TestEdgeRows(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&b, "l%d\n", i)
	}
	d := newDisk(map[string]string{"a": b.String()})
	m := New(d)
	defer m.Close()
	m.Edges = true
	m.Set([]Entry{code("x", "a", 30, 31), code("y", "a", 40, 40)})
	if n := m.Snapshot().Len(); n != 2 {
		t.Fatalf("%d items for two excerpts: edge rows are gone", n)
	}
	want := func(w ...string) {
		t.Helper()
		if got := edgeTexts(m); strings.Join(got, "|") != strings.Join(w, "|") {
			t.Fatalf("edge counts %q, want %q", got, w)
		}
	}
	// 61 lines, the last the empty one after the last break, which is not
	// counted (nothing to show): x 29-30, y 39 (from 0)
	want("↑ 29", "↓ 8", "↑ 8", "↓ 20")
	x, y := mustID(t, m, "x"), mustID(t, m, "y")
	m.ExpandEdge(x, true) // a step
	want("↑ 9", "↓ 8", "↑ 8", "↓ 20")
	m.ExpandEdge(x, true) // what remains
	want("↓ 8", "↑ 8", "↓ 20")
	m.ExpandEdge(x, false) // the lines between, not into y
	want("↓ 20")
	m.ExpandEdge(y, false)
	want()
	if f, l, ok := m.lives["y"].X.Lines(d.docs["a"].Buf.Snapshot()); !ok || f != 39 || l != 59 {
		t.Fatalf("y shows %d-%d", f, l)
	}

	// another writer adds two lines at the top: the next Recount counts
	// them, in place
	m.Action(ActShrink + "x")
	want("↑ 3", "↓ 3", "↑ 3")
	buf := d.docs["a"].Buf
	s := buf.Snapshot()
	cs, err := change.New(s.Text().Len(), change.Replace{Start: 0, End: 0, Text: "n1\nn2\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buf.Apply(buffer.Tx{Actor: view.Agent, Base: s.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	before := m.Snapshot()
	m.Recount()
	want("↑ 5", "↓ 3", "↑ 3")
	if m.Snapshot() != before {
		t.Fatal("Recount built for edge counts alone")
	}

	// Grows names the excerpt and the side (changed, job B: no one-line
	// fold before it; a fold's rows: fold_test.go)
	id, below, ok := m.Grows(ActBelow + "y")
	if yid := mustID(t, m, "y"); !ok || !below || id != yid {
		t.Fatalf("Grows: %v %v %v", id, below, ok)
	}
	if _, _, ok := m.Grows(ActZoom + "y"); ok {
		t.Fatal("Grows of a zoom")
	}
}

func mustID(t *testing.T, m *MB, key string) view.ItemID {
	t.Helper()
	id, ok := m.ID(key)
	if !ok {
		t.Fatalf("no item %s", key)
	}
	return id
}
