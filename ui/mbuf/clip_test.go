package mbuf

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// The clip of consecutive excerpts of one buffer is a function of the
// snapshot (note 06 plan, step 3, layer A): asked again for an older
// snapshot it gives that snapshot's answer; another writer's edits move it
// and change neither excerpt's counts; a head between two excerpts does
// not part them, an excerpt of another file does.
func TestClipIsOfTheSnapshot(t *testing.T) {
	const ten = "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nl10\n"
	d := newDisk(map[string]string{"a": ten, "b": ten})
	m := New(d)
	defer m.Close()
	head := Entry{Key: "h", Head: &view.HeadRow{Kind: view.HeadFile}}
	m.Set([]Entry{code("x", "a", 2, 5), head, code("y", "a", 4, 7), code("z", "a", 3, 4), code("w", "b", 1, 1), code("v", "a", 6, 6)})
	items := map[string]view.Item{}
	s := m.Snapshot()
	for _, k := range []string{"x", "y", "z", "w", "v"} {
		id, _ := m.ID(k)
		for i := 0; i < s.Len(); i++ {
			if s.Item(i).ID == id {
				items[k] = s.Item(i)
			}
		}
	}
	buf := d.docs["a"].Buf
	at := func(k string, snap *buffer.Snapshot) view.Window {
		t.Helper()
		w, ok := items[k].Text.Window(snap)
		if !ok {
			t.Fatalf("%s: no window", k)
		}
		return w
	}
	s1 := buf.Snapshot()
	if w := at("y", s1); w.First != 5 || w.Last != 6 || w.Above != 2 || w.Hide {
		t.Fatalf("y in s1: %+v, want lines 5-6 (from 0), 2 above shown by x", w)
	}
	if w := at("z", s1); !w.Hide || len(w.Blocks) != 1 || w.Blocks[0].Lines[0] != "shown above" {
		t.Fatalf("z in s1: %+v, want hidden, shown above", w)
	}
	if w := at("v", d.docs["a"].Buf.Snapshot()); w.Hide || w.First != 5 || w.Above != 0 {
		t.Fatalf("v (after b's excerpt): %+v, want lines 5-5 unclipped", w)
	}
	yx, xx := m.lives["y"].X, m.lives["x"].X
	by, ay := yx.Context()
	bx, ax := xx.Context()

	// another writer puts three lines between l5 and l6: y's focus is l4-l7,
	// so they are inside y and x's last line (l5) is still above y's
	text := s1.Text()
	cs, err := change.New(text.Len(), change.Replace{Start: text.LineStart(5), End: text.LineStart(5), Text: "n1\nn2\nn3\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buf.Apply(buffer.Tx{Actor: view.Agent, Base: s1.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	s2 := buf.Snapshot()
	if w := at("y", s2); w.First != 5 || w.Last != 9 || w.Above != 2 {
		t.Fatalf("y in s2: %+v, want lines 5-9", w)
	}
	// and the old snapshot's answer is the old one
	if w := at("y", s1); w.First != 5 || w.Last != 6 || w.Above != 2 {
		t.Fatalf("y in s1 again: %+v", w)
	}
	// l2 and l3 deleted: x (l4-l5 left) and y (from l4) still overlap by two
	text = s2.Text()
	cs, err = change.New(text.Len(), change.Replace{Start: text.LineStart(1), End: text.LineStart(3)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buf.Apply(buffer.Tx{Actor: view.Agent, Base: s2.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	s3 := buf.Snapshot()
	if w := at("y", s3); w.Above != 2 || w.First != 3 || w.Last != 7 {
		t.Fatalf("y in s3: %+v, want lines 3-7, 2 above shown by x", w)
	}
	if b, a := yx.Context(); b != by || a != ay {
		t.Fatalf("y's counts moved: %d,%d -> %d,%d", by, ay, b, a)
	}
	if b, a := xx.Context(); b != bx || a != ax {
		t.Fatalf("x's counts moved: %d,%d -> %d,%d", bx, ax, b, a)
	}
}
