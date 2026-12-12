package mbuf

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// capState is the whole of the builder's cap state a patch may change
// (PatchFile), and the host's holds, in words.
func capState[T Holder](b *Builder[T], d *fakeDisk) string {
	done := map[string]string{}
	for n, f := range b.done {
		done[n] = fmt.Sprintf("%p counted=%v", f, f.counted)
	}
	return fmt.Sprintf("done=%v counted=%d uncounted=%v held=%v hostHeld=%v placed=%v",
		done, b.doneCounted, slices.Sorted(maps.Keys(b.doneUncounted)),
		slices.Sorted(maps.Keys(b.held)), slices.Sorted(maps.Keys(d.held)),
		[]bool{b.Placed("a"), b.Placed("b"), b.Placed("c"), b.Placed("d"), b.LivePlaced("c")})
}

// capCounts is capState without the holds: a refused patch's holds stay
// until the next Done (released at once, the host could read it again).
func capCounts[T Holder](b *Builder[T]) string {
	done := map[string]string{}
	for n, f := range b.done {
		done[n] = fmt.Sprintf("%p counted=%v", f, f.counted)
	}
	return fmt.Sprintf("done=%v counted=%d uncounted=%v placed=%v",
		done, b.doneCounted, slices.Sorted(maps.Keys(b.doneUncounted)),
		[]bool{b.Placed("a"), b.Placed("b"), b.Placed("c"), b.Placed("d"), b.LivePlaced("c")})
}

// A patch refused after reading its first, second or last file puts back
// the whole cap state but the holds (PatchUndo); one kept (PatchKeep) keeps what it read.
func TestPatchUndoPutsBackCapState(t *testing.T) {
	for _, reads := range [][]string{{"c"}, {"c", "d"}, {"a", "b", "c", "d"}} {
		t.Run(fmt.Sprint(reads), func(t *testing.T) {
			d := newDisk(map[string]string{"a": five, "b": five, "c": five, "d": five})
			b := NewBuilder[*Excerpt](d)
			t.Cleanup(b.Close)
			b.Begin(5)
			b.File("a")
			// b has unsaved edits: read live, not counted
			if _, err := d.Acquire("b"); err != nil {
				t.Fatal(err)
			}
			s := d.docs["b"].Buf.Snapshot()
			cs, err := change.New(s.Text().Len(), change.Replace{Start: 0, End: 0, Text: "x"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := d.docs["b"].Buf.Apply(buffer.Tx{Actor: view.Human, Base: s.Rev(), Changes: cs}); err != nil {
				t.Fatal(err)
			}
			b.File("b")
			b.Done()
			// b saved since (undone): PatchFile counts it, a change to undo too
			d.docs["b"].Close()
			d.docs["b"] = view.NewDocument(five, buffer.Options{})
			before := capCounts(b)
			for _, p := range reads {
				b.PatchFile(p)
			}
			if mid := capCounts(b); mid == before {
				t.Fatalf("premise: PatchFile(%v) changed nothing", reads)
			}
			b.PatchUndo()
			if after := capCounts(b); after != before {
				t.Errorf("refused after %v:\nbefore %s\nafter  %s", reads, before, after)
			}
			for _, p := range reads {
				b.PatchFile(p)
			}
			kept := capCounts(b)
			b.PatchKeep()
			b.PatchUndo() // nothing left to undo
			if got := capCounts(b); got != kept {
				t.Errorf("kept then undone:\nkept %s\ngot  %s", kept, got)
			}
		})
	}
}
