package merge3

// Review 3: properties of Merge on random small texts (few distinct lines,
// so that equal lines and moves are common, where a line comparison has
// choices to make).

import (
	"math/rand"
	"strings"
	"testing"
)

func r3rand(rng *rand.Rand, n int, eol bool) string {
	words := []string{"a", "b", "c", "{", "}", ""}
	var sb strings.Builder
	for i := range n {
		sb.WriteString(words[rng.Intn(len(words))])
		if i < n-1 || eol {
			sb.WriteString("\n")
		}
	}
	return sb.String()
}

// r3edit changes k random places of s: replaces, deletes or inserts a line.
func r3edit(rng *rand.Rand, s string, k int, tag string) string {
	ls := lines(s)
	for range k {
		at := 0
		if len(ls) > 0 {
			at = rng.Intn(len(ls) + 1)
		}
		switch op := rng.Intn(3); {
		case op == 0 && at < len(ls):
			ls[at] = tag + "\n"
		case op == 1 && at < len(ls):
			ls = append(ls[:at:at], ls[at+1:]...)
		default:
			if at == len(ls) && len(ls) > 0 && !strings.HasSuffix(ls[len(ls)-1], "\n") {
				ls[len(ls)-1] += "\n"
			}
			ls = append(ls[:at:at], append([]string{tag + "\n"}, ls[at:]...)...)
		}
	}
	return join(ls)
}

// PROMISE (package comment): "a three-way merge by lines that never
// guesses": with no conflict, the result holds both sides' changes, so it
// cannot depend on which side is called ours; a merge with an unchanged
// side is the other side; and a line that one side wrote and the other did
// not delete is in the result.
// CLASS: merge3 correctness on texts with repeated lines.
func TestZZReview3MergeProperties(t *testing.T) {
	rng := rand.New(rand.NewSource(33))
	bad := 0
	for i := 0; i < 200000 && bad < 5; i++ {
		base := r3rand(rng, rng.Intn(9), rng.Intn(4) > 0)
		ours := r3edit(rng, base, rng.Intn(3), "OURS")
		theirs := r3edit(rng, base, rng.Intn(3), "THEIRS")
		e1, c1 := Merge(base, ours, theirs)
		e2, c2 := Merge(base, theirs, ours)
		if got := Apply(base, mustNoConflict(Merge(base, base, theirs))); got != theirs {
			bad++
			t.Errorf("unchanged ours: base %q theirs %q merged to %q", base, theirs, got)
		}
		if (c1 == 0) != (c2 == 0) {
			bad++
			t.Errorf("conflict depends on the side: base %q ours %q theirs %q: %d vs %d", base, ours, theirs, c1, c2)
			continue
		}
		if c1 > 0 {
			continue
		}
		r1, r2 := Apply(ours, e1), Apply(theirs, e2)
		if r1 != r2 {
			bad++
			t.Errorf("result depends on the side: base %q ours %q theirs %q: %q vs %q", base, ours, theirs, r1, r2)
			continue
		}
		if strings.Count(r1, "OURS\n") < strings.Count(ours, "OURS\n") || strings.Count(r1, "THEIRS\n") < strings.Count(theirs, "THEIRS\n") {
			bad++
			t.Errorf("a written line is missing: base %q ours %q theirs %q merged to %q", base, ours, theirs, r1)
		}
	}
}

func mustNoConflict(e []Edit, c int) []Edit {
	if c != 0 {
		panic("conflict with an unchanged side")
	}
	return e
}
