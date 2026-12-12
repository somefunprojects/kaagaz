package view

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// R51(1)/R52(1): across files, the view undoes "in the order they made
// them". history joins an entry into its file's open group by time and
// adjacency only, and the shared Seq is re-taken at the join, so typing
// x in A, then y in B, then z next to x in A (all within the 500 ms
// group delay) makes A's group {x, z} newer than B's {y}: the view's
// first Cmd-Z takes out x too, before y, which was typed after x. In one
// file the y in between would have closed x's group.
func TestZZRevUndoCrossFileJoinOrder(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	clock := func() time.Time { return now }
	a := NewDocument("A\n", buffer.Options{Now: clock})
	b := NewDocument("B\n", buffer.Options{Now: clock})
	t.Cleanup(a.Close)
	t.Cleanup(b.Close)
	typ := func(d *Document, at int, s string) {
		t.Helper()
		now = now.Add(50 * time.Millisecond)
		snap := d.Buf.Snapshot()
		cs, err := change.New(snap.Text().Len(), change.Replace{Start: at, End: at, Text: s})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Buf.Apply(buffer.Tx{Actor: Human, Base: snap.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
	}
	typ(a, 1, "x") // "Ax\n"
	typ(b, 1, "y") // "By\n"
	typ(a, 2, "z") // "Axz\n"
	d, ok := pickGroup([]*Document{a, b}, false)
	if !ok {
		t.Fatal("nothing to undo")
	}
	if _, err := d.Hist.Undo(Human); err != nil {
		t.Fatal(err)
	}
	at, bt := a.Buf.Snapshot().Text().String(), b.Buf.Snapshot().Text().String()
	if at != "Ax\n" || bt != "By\n" {
		t.Fatalf("first view undo: a %q, b %q; want only z undone (a \"Ax\\n\", b \"By\\n\"): x, typed before y, was undone with z", at, bt)
	}
}
