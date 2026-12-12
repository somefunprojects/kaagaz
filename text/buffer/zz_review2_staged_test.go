package buffer

// Independent review 2: internal tests (need prepared.rebaseOnto and diffLines).

import (
	"math/rand/v2"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

func r2set(t testing.TB, n int, e ...change.Replace) change.Set {
	t.Helper()
	cs, err := change.New(n, e...)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

// The conflict rule says an insertion strictly inside text deleted since the
// base is a conflict. Apply rebases in stages when the head moves while it
// rebases without the lock; each stage only sees its own slice of the log.
// An insertion at the join of two deletions made in different stages touches
// each one and conflicts with neither.
func TestReview2StagedRebaseMissesConflict(t *testing.T) {
	b := New(rope.FromString("0123456789"), Options{})
	s0 := b.Snapshot()
	if _, err := b.Apply(Tx{Actor: 1, Base: 0, Changes: r2set(t, 10, change.Replace{Start: 5, End: 10})}); err != nil {
		t.Fatal(err)
	}
	s1 := b.Snapshot()
	if _, err := b.Apply(Tx{Actor: 1, Base: 1, Changes: r2set(t, 5, change.Replace{Start: 0, End: 5})}); err != nil {
		t.Fatal(err)
	}
	s2 := b.Snapshot()
	agent := r2set(t, 10, change.Replace{Start: 5, End: 5, Text: "A"})

	one := prepared{at: s0, cs: agent}
	one.rebaseOnto(s2)
	staged := prepared{at: s0, cs: agent}
	staged.rebaseOnto(s1)
	staged.rebaseOnto(s2)
	t.Logf("one shot: conflicts=%d cs=%v; staged: conflicts=%d cs=%v", len(one.conflicts), one.cs, len(staged.conflicts), staged.cs)
	if len(one.conflicts) != 1 {
		t.Fatalf("one-shot rebase should conflict, got %d", len(one.conflicts))
	}
	if len(staged.conflicts) != len(one.conflicts) {
		t.Errorf("staged rebase reports %d conflicts and would apply %v; one-shot reports %d: the outcome depends on scheduling",
			len(staged.conflicts), staged.cs, len(one.conflicts))
	}
}

// The same through the public API, racing: the stale agent Tx has a long
// tail (so it rebases without the lock) while the human commits the second
// deletion. Counts how often the insertion lands with no conflict.
func TestReview2StagedRebaseRace(t *testing.T) {
	silent, conflicted := 0, 0
	const trials = 300
	for range trials {
		b := New(rope.FromString("0123456789"+strings.Repeat("z", 64)), Options{})
		n := b.Snapshot().Text().Len()
		agent := r2set(t, n, change.Replace{Start: 5, End: 5, Text: "A"})
		b.Apply(Tx{Actor: 1, Base: 0, Changes: r2set(t, n, change.Replace{Start: 5, End: 10})})
		for range 3000 { // filler far away, so the stale tail is long
			s := b.Snapshot()
			l := s.Text().Len()
			b.Apply(Tx{Actor: 1, Base: s.Rev(), Changes: r2set(t, l, change.Replace{Start: l, End: l, Text: "f"})})
		}
		var wg sync.WaitGroup
		var res Result
		wg.Add(2)
		go func() {
			defer wg.Done()
			res, _ = b.Apply(Tx{Actor: 2, Base: 0, Changes: agent})
		}()
		go func() {
			defer wg.Done()
			s := b.Snapshot()
			b.Apply(Tx{Actor: 1, Base: s.Rev(), Changes: r2set(t, s.Text().Len(), change.Replace{Start: 0, End: 5})})
		}()
		wg.Wait()
		text := b.Snapshot().Text().String()
		switch {
		case len(res.Conflicts) > 0:
			conflicted++
		case strings.HasPrefix(text, "A") && !res.Applied.IsEmpty():
			// Applied; was the human's second deletion already in? If the
			// agent committed first the human's deletion is a fresh edit and
			// that is fine. Only count runs where the agent's entry is last.
			if e, _ := b.Snapshot().Entry(b.Snapshot().Rev()); e.Actor == 2 {
				silent++
			}
		}
	}
	t.Logf("%d trials: %d conflicts, %d silent merges into text deleted on both sides", trials, conflicted, silent)
	if silent > 0 {
		t.Errorf("%d of %d racing runs applied an insertion strictly inside deleted text with no conflict", silent, trials)
	}
}

// diffLines hunks must turn a into b.
func TestReview2DiffLines(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 7))
	lines := []string{"a\n", "b\n", "c\n", "\n", "a\r\n", "é\n", "x"}
	gen := func() string {
		var sb strings.Builder
		for range r.IntN(9) {
			sb.WriteString(lines[r.IntN(len(lines))])
		}
		return sb.String()
	}
	for range 200000 {
		a, bb := gen(), gen()
		hunks, ok := diffLines(a, bb)
		if !ok {
			t.Fatalf("diffLines(%q,%q) gave up", a, bb)
		}
		var out strings.Builder
		pa := 0
		for _, h := range hunks {
			if h.a0 < pa || h.a1 < h.a0 || h.b1 < h.b0 {
				t.Fatalf("bad hunk %+v for %q -> %q", h, a, bb)
			}
			out.WriteString(a[pa:h.a0])
			out.WriteString(bb[h.b0:h.b1])
			pa = h.a1
		}
		out.WriteString(a[pa:])
		if out.String() != bb {
			t.Fatalf("diffLines(%q,%q): hunks %v give %q", a, bb, hunks, out.String())
		}
	}
}
