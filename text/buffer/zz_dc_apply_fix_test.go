package buffer

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Reviewer (decide-then-commit #2): Buffer.apply checks cur.readOnly without
// b.mu (buffer.go:304), then replays the base and rebases before taking b.mu
// to commit (363-399). Fix() (655) sets readOnly=roFixed while keeping the
// same rev, so Apply neither notices Fix() under b.mu nor preserves readOnly
// in commit (434-441): the edit lands in a fixed buffer and makes the buffer
// editable again.
func TestZZDCApplyRacesFix(t *testing.T) {
	b := New(rope.FromString("hello world\n"), Options{})

	applyAtEnd := func(base Rev, ins string) Rev {
		t.Helper()
		snap := b.Snapshot()
		n := snap.Text().Len()
		cs, err := change.New(n, change.Replace{Start: n, End: n, Text: ins})
		if err != nil {
			t.Fatal(err)
		}
		res, err := b.Apply(Tx{Actor: 1, Base: base, Changes: cs})
		if err != nil {
			t.Fatal(err)
		}
		return res.Rev
	}

	// Rev 0 is pinned as saved; advance to rev 2 so rev 1 is unpinned and
	// SnapshotAt(1) replays the log off b.mu, firing logReadHook.
	r1 := applyAtEnd(0, "a")
	r2 := applyAtEnd(r1, "b")
	if r1 != 1 || r2 != 2 {
		t.Fatalf("premise: expected revs 1 and 2, got %d and %d", r1, r2)
	}
	wantText := b.Snapshot().Text().String() // "hello world\nab"

	// Edit against unpinned base rev 1 ("hello world\na", len 13), disjoint from rev 2.
	cs, err := change.New(len("hello world\na"), change.Replace{Start: 0, End: 0, Text: "X"})
	if err != nil {
		t.Fatal(err)
	}

	var fixed atomic.Bool
	hook := func(int) {
		if fixed.CompareAndSwap(false, true) {
			b.Fix()
		}
	}
	logReadHook.Store(&hook)
	t.Cleanup(func() { logReadHook.Store(nil) })

	res, err := b.Apply(Tx{Actor: 2, Base: r1, Changes: cs})
	if !fixed.Load() {
		t.Fatal("premise: logReadHook never fired during Apply")
	}

	snap := b.Snapshot()
	if !errors.Is(err, ErrReadOnly) || !snap.Fixed() || snap.Rev() != r2 || snap.Text().String() != wantText {
		t.Fatalf("Apply raced Fix() and overwrote read-only state: err=%v (want ErrReadOnly), res.Rev=%d, snap.Rev=%d (want %d), snap.Fixed=%v (want true), text=%q (want %q)",
			err, res.Rev, snap.Rev(), r2, snap.Fixed(), snap.Text().String(), wantText)
	}
}
