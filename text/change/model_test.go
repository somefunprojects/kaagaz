package change

import (
	"flag"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/rope"
)

// This file holds the generators and the naive model the change sets are
// checked against.

var seedFlag = flag.Uint64("seed", 0, "seed for randomised tests (0 picks one from the clock)")

func newRand(t testing.TB) *rand.Rand {
	seed := *seedFlag
	if seed == 0 {
		seed = uint64(time.Now().UnixNano())
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("reproduce with: go test ./text/change -run '%s' -seed %d", t.Name(), seed)
		}
	})
	return rand.New(rand.NewPCG(seed, 0x9e3779b97f4a7c15))
}

// source is the randomness the generators need. *rand.Rand provides it,
// and so does bytesSource, which lets fuzz targets drive the same
// generators.
type source interface{ IntN(int) int }

// bytesSource draws numbers from fuzz input, and zeros once it runs out.
type bytesSource []byte

func (b *bytesSource) IntN(n int) int {
	if len(*b) == 0 {
		return 0
	}
	v := int((*b)[0])
	*b = (*b)[1:]
	if n > 256 && len(*b) > 0 {
		v = v<<8 | int((*b)[0])
		*b = (*b)[1:]
	}
	return v % n
}

var pieces = []string{"a", "b", "c", "\n", "\r\n", "é", "中", "😀"}

func randText(rng source, maxPieces int) string {
	var b strings.Builder
	for range rng.IntN(maxPieces + 1) {
		b.WriteString(pieces[rng.IntN(len(pieces))])
	}
	return b.String()
}

// boundaries returns the rune boundaries of s.
func boundaries(s string) []int {
	var bs []int
	for i := range s {
		bs = append(bs, i)
	}
	return append(bs, len(s))
}

// randEdits returns random non-overlapping replacements on rune boundaries
// of doc, in random order, including touching ones and no-ops.
func randEdits(rng source, doc string) []Replace {
	bs := boundaries(doc)
	var cuts []int
	for range rng.IntN(7) {
		cuts = append(cuts, bs[rng.IntN(len(bs))])
	}
	slices.Sort(cuts)
	var edits []Replace
	for i := 0; i+1 < len(cuts); i += 1 + rng.IntN(2) { // stepping by 1 makes edits touch
		e := Replace{cuts[i], cuts[i+1], randText(rng, 2)}
		if rng.IntN(4) == 0 {
			e.End = e.Start // insertion
		}
		edits = append(edits, e)
	}
	if len(cuts) == 1 {
		edits = append(edits, Replace{cuts[0], cuts[0], randText(rng, 2)})
	}
	for i := len(edits) - 1; i > 0; i-- { // shuffle; New sorts
		j := rng.IntN(i + 1)
		if sameKey(edits[i], edits[j]) {
			continue // keep the order of insertions at one point
		}
		edits[i], edits[j] = edits[j], edits[i]
	}
	return edits
}

func sameKey(a, b Replace) bool { return a.Start == b.Start && a.End == b.End }

func randSet(t testing.TB, rng source, doc string) Set {
	t.Helper()
	s, err := New(len(doc), randEdits(rng, doc)...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

// apply is the naive model of Set.Apply.
func apply(doc string, s Set) string {
	var b strings.Builder
	pos := 0
	for _, e := range s.edits {
		b.WriteString(doc[pos:e.Start])
		b.WriteString(e.Text)
		pos = e.End
	}
	b.WriteString(doc[pos:])
	return b.String()
}

// applyRope applies s with the real Apply and checks the inverse undoes it.
func applyRope(t testing.TB, doc string, s Set) string {
	t.Helper()
	r, inv := s.Apply(rope.FromString(doc))
	checkCanonical(t, inv)
	if back, _ := inv.Apply(r); back.String() != doc {
		t.Fatalf("inverse of %v gives %q, want %q", s, back, doc)
	}
	return r.String()
}

// checkCanonical verifies the representation invariant of Set.
func checkCanonical(t testing.TB, s Set) {
	t.Helper()
	after := s.lenBefore
	for i, e := range s.edits {
		switch {
		case e.Start < 0 || e.Start > e.End || e.End > s.lenBefore:
			t.Fatalf("%v: edit %d out of range", s, i)
		case e.isNoop():
			t.Fatalf("%v: edit %d is a no-op", s, i)
		case i > 0 && e.Start <= s.edits[i-1].End:
			t.Fatalf("%v: edits %d and %d touch or overlap", s, i-1, i)
		}
		after += len(e.Text) - (e.End - e.Start)
	}
	if after != s.lenAfter {
		t.Fatalf("%v: lenAfter %d, want %d", s, s.lenAfter, after)
	}
}

// deletedBytes marks the bytes of the original text that s deletes.
func deletedBytes(s Set) []bool {
	del := make([]bool, s.lenBefore)
	for _, e := range s.edits {
		for i := e.Start; i < e.End; i++ {
			del[i] = true
		}
	}
	return del
}

// modelTracks is the definition of the tracking modes: they look at the
// original bytes on either side of pos.
func modelTracks(del []bool, pos int, mode MapMode) bool {
	before := pos > 0 && del[pos-1]
	after := pos < len(del) && del[pos]
	switch mode {
	case TrackDel:
		return !(before && after)
	case TrackBefore:
		return !before
	case TrackAfter:
		return !after
	}
	return true
}
