package history

import (
	"errors"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

func TestUndoOnFixedBuffer(t *testing.T) {
	b, h, _ := setup("hello\n")
	edit(t, b, human, ins(0, "X"))
	edit(t, b, human, ins(7, "Y"))
	b.Fix()

	wantText := b.Snapshot().Text().String()
	wantRev := b.Snapshot().Rev()

	res, err := h.Undo(human)
	if !errors.Is(err, buffer.ErrReadOnly) {
		t.Fatalf("Undo on fixed buffer: err=%v, want ErrReadOnly (res=%+v)", err, res)
	}
	snap := b.Snapshot()
	if !snap.Fixed() || snap.Rev() != wantRev || snap.Text().String() != wantText {
		t.Fatalf("fixed buffer mutated by Undo: fixed=%v rev=%d text=%q", snap.Fixed(), snap.Rev(), snap.Text().String())
	}
	undo, redo := h.Groups(human)
	if len(undo) != 2 || len(redo) != 0 {
		t.Fatalf("undo/redo stacks changed on refused Undo: undo=%d redo=%d", len(undo), len(redo))
	}

	// Concurrent Undo vs Fix must never land an undo into a fixed buffer.
	for range 10 {
		b2, h2, _ := setup("seed\n")
		edit(t, b2, human, ins(0, "1"))
		edit(t, b2, human, ins(6, "2"))
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, err := h2.Undo(human)
			if err != nil && !errors.Is(err, buffer.ErrReadOnly) && !errors.Is(err, ErrNothing) {
				t.Errorf("unexpected Undo error: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			b2.Fix()
		}()
		wg.Wait()
		if !b2.Snapshot().Fixed() {
			t.Fatal("buffer lost Fixed() after concurrent Undo and Fix")
		}
		cs, err := change.New(b2.Snapshot().Text().Len(), ins(0, "Z"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b2.Apply(buffer.Tx{Actor: human, Base: b2.Snapshot().Rev(), Changes: cs}); !errors.Is(err, buffer.ErrReadOnly) {
			t.Fatalf("Apply after Fix returned %v, want ErrReadOnly", err)
		}
	}
}
