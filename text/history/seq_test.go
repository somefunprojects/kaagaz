package history

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// GroupInfo.Seq orders groups across histories in the order they were
// last added to: one counter shared by every History, taken when a group
// is made, when an entry joins it, and for the group an undo makes.
func TestSeqAcrossHistories(t *testing.T) {
	now := time.Unix(0, 0)
	clock := func() time.Time { return now }
	ba, bb := buffer.New(rope.FromString(""), buffer.Options{Now: clock}), buffer.New(rope.FromString(""), buffer.Options{Now: clock})
	ha, hb := New(ba, Options{}), New(bb, Options{})
	defer ha.Close()
	defer hb.Close()
	typ := func(b *buffer.Buffer, s string, g buffer.GroupHint) {
		snap := b.Snapshot()
		n := snap.Text().Len()
		cs, err := change.New(n, change.Replace{Start: n, End: n, Text: s})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.Apply(buffer.Tx{Actor: 1, Base: snap.Rev(), Changes: cs, Group: g}); err != nil {
			t.Fatal(err)
		}
	}
	top := func(h *History, redo bool) GroupInfo {
		u, r := h.Groups(1)
		if redo {
			return r[len(r)-1]
		}
		return u[len(u)-1]
	}
	typ(ba, "a", buffer.GroupNew)
	typ(bb, "b", buffer.GroupNew)
	if top(ha, false).Seq >= top(hb, false).Seq {
		t.Fatal("b's group, made later, has no higher Seq")
	}
	typ(ba, "a", buffer.GroupJoin) // joins a's group: now the latest
	if u, _ := ha.Groups(1); len(u) != 1 || top(ha, false).Seq <= top(hb, false).Seq {
		t.Fatal("a joined group's Seq did not move past b's")
	}
	if _, err := hb.Undo(1); err != nil {
		t.Fatal(err)
	}
	if top(hb, true).Seq <= top(ha, false).Seq {
		t.Fatal("the group an undo made has no higher Seq than every group before it")
	}
}
