package buffer

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// FINDING (expected to fail). A HeadOnly transaction whose base is already
// behind the head when Apply is entered can only be Stale: revisions never
// go back, so one comparison of two numbers decides it. Apply instead
// rebuilds the text of the old base by replaying the log (SnapshotAt),
// checks the change against it, runs the line diff of the whole change
// (refine), and only then looks at the head. So:
//
//   - the refusal costs work in proportion to how far the head has moved
//     and to the size of the change, exactly when the buffer is busy (the
//     view computes a three-way merge from a snapshot and submits it
//     afterwards: stale on entry is its usual stale case, and it retries);
//   - the refusal leaves a trace: the rebuilt old revision is kept in the
//     buffer (Buffer.recent), a whole second text held for a transaction
//     that DECISIONS item 10a says does "nothing".
//
// Work is counted in allocations and in the kept snapshot, not in time.
func TestZZReviewHeadOnlyStaleOnEntryDoesNoWork(t *testing.T) {
	const lines = 400
	start := strings.Repeat("some line of text\n", lines)
	// build returns a buffer e entries ahead of start. Every entry flips the
	// first byte, so the text at every even revision is start again and one
	// change set fits all of them.
	build := func(e int) *Buffer {
		b := New(rope.FromString(start), Options{})
		for i := range e {
			to := "S"
			if i%2 == 1 {
				to = "s"
			}
			cs, err := change.New(len(start), change.Replace{Start: 0, End: 1, Text: to})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := b.Apply(Tx{Actor: 1, Base: Rev(i), Changes: cs}); err != nil {
				t.Fatal(err)
			}
		}
		return b
	}
	// The merge: the whole text replaced, two lines changed, as the view's
	// reload and merge submit it.
	merged := strings.Replace(start, "some line", "SOME LINE", 2)
	whole, err := change.New(len(start), change.Replace{Start: 0, End: len(start), Text: merged})
	if err != nil {
		t.Fatal(err)
	}
	stale := func(b *Buffer, base Rev) {
		before := b.Snapshot()
		res, err := b.Apply(Tx{Actor: 2, Base: base, Changes: whole, HeadOnly: true})
		if err != nil || !res.Stale || res.Rev != before.Rev() || b.Snapshot() != before {
			t.Fatalf("base %d at head %d: %+v, %v", base, before.Rev(), res, err)
		}
	}

	t.Run("no snapshot of the old base is kept", func(t *testing.T) {
		b := build(64)
		stale(b, 2) // not revision 0: the saved revision is pinned
		b.mu.Lock()
		kept := b.recent
		b.mu.Unlock()
		if kept != nil {
			t.Fatalf("a refused head-only transaction left the text of revision %d rebuilt and held in the buffer", kept.rev)
		}
	})

	t.Run("the cost does not grow with the distance to the head", func(t *testing.T) {
		// Two bases far from each other and from the head, in turn, so that
		// the one rebuilt snapshot the buffer caches never serves the next.
		cost := func(e int) float64 {
			b := build(e)
			i := 0
			return testing.AllocsPerRun(10, func() {
				stale(b, Rev(2+i%2*(e/2))) // never the pinned revision 0
				i++
			})
		}
		near, far := cost(8), cost(4096)
		t.Logf("allocations for one refusal: %.0f at 8 entries behind, %.0f at 4096", near, far)
		if far > near+16 {
			t.Fatalf("refusing a head-only transaction took %.0f allocations with the head 4096 entries ahead, %.0f with 8: "+
				"the refusal replays the log before it compares the revisions", far, near)
		}
	})

	t.Run("the cost does not grow with the change", func(t *testing.T) {
		// The same refusal for a one-byte change and for the whole text
		// rewritten: neither can apply, so neither needs to be read.
		b := build(2)
		small, err := change.New(len(start), change.Replace{Start: 0, End: 1, Text: "Z"})
		if err != nil {
			t.Fatal(err)
		}
		// every line changed: the line diff gives up only after its full budget
		all, err := change.New(len(start), change.Replace{Start: 0, End: len(start), Text: strings.ToUpper(start)})
		if err != nil {
			t.Fatal(err)
		}
		cost := func(cs change.Set) float64 {
			return testing.AllocsPerRun(10, func() {
				res, err := b.Apply(Tx{Actor: 2, Base: 0, Changes: cs, HeadOnly: true})
				if err != nil || !res.Stale {
					t.Fatalf("%+v, %v", res, err)
				}
			})
		}
		one, rewrite := cost(small), cost(all)
		t.Logf("allocations for one refusal: %.0f for one byte, %.0f for the whole text", one, rewrite)
		if rewrite > one+16 {
			t.Fatalf("refusing a stale whole-text rewrite took %.0f allocations, a stale one-byte change %.0f: "+
				"the change is diffed by lines before the revisions are compared", rewrite, one)
		}
	})
}
