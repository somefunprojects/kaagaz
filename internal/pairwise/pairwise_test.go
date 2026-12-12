package pairwise

import (
	"math/rand"
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func TestMain(m *testing.M) {
	testgit.ClearInherited()
	os.Exit(m.Run())
}

// For random axis shapes and random allowed sets: every pair (and every
// value) that some allowed tuple holds is in a returned tuple, every
// returned tuple is allowed and distinct, and the set is the same each call.
func TestCasesCoverEveryAllowedPair(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for trial := 0; trial < 300; trial++ {
		sizes := make([]int, 1+r.Intn(5))
		for i := range sizes {
			sizes[i] = 1 + r.Intn(7)
		}
		var allowed func([]int) bool
		if trial%2 == 1 {
			salt := r.Int63()
			cut := r.Intn(4) // drop about a quarter of the tuples, or none
			allowed = func(idx []int) bool {
				h := salt
				for _, v := range idx {
					h = h*31 + int64(v) + 7
				}
				return cut == 0 || (h>>3)%4 != 0
			}
		}
		got := Cases(sizes, allowed)
		seen := map[string]bool{}
		for _, c := range got {
			if allowed != nil && !allowed(c) {
				t.Fatalf("sizes %v: returned a tuple not allowed: %v", sizes, c)
			}
			if seen[key(c)] {
				t.Fatalf("sizes %v: returned %v twice", sizes, c)
			}
			seen[key(c)] = true
		}
		have := map[pair]bool{}
		values := map[[2]int]bool{}
		for _, c := range got {
			for _, p := range pairsOf(c) {
				have[p] = true
			}
			for i, v := range c {
				values[[2]int{i, v}] = true
			}
		}
		total := 0
		each(sizes, func(idx []int) {
			if allowed != nil && !allowed(idx) {
				return
			}
			total++
			for _, p := range pairsOf(idx) {
				if !have[p] {
					t.Fatalf("sizes %v: pair %+v of allowed tuple %v is never run (cases %v)", sizes, p, idx, got)
				}
			}
			for i, v := range idx { // every value: implied by pairs, checked on its own
				if !values[[2]int{i, v}] {
					t.Fatalf("sizes %v: value %d of axis %d never runs", sizes, v, i)
				}
			}
		})
		if len(got) > total {
			t.Fatalf("sizes %v: %d cases from %d allowed tuples", sizes, len(got), total)
		}
		again := Cases(sizes, allowed)
		if len(again) != len(got) {
			t.Fatalf("sizes %v: not deterministic", sizes)
		}
		for i := range got {
			if key(again[i]) != key(got[i]) {
				t.Fatalf("sizes %v: not deterministic at %d", sizes, i)
			}
		}
	}
}

// The point is a cut: on the shapes the tests use, far fewer than the product.
func TestCasesAreSmall(t *testing.T) {
	for _, c := range []struct {
		sizes []int
		most  int
	}{
		{[]int{14, 4, 7}, 110},           // r801: 392
		{[]int{2, 4, 22}, 96},            // g84 attack, -short surfaces: 176
		{[]int{4, 3, 7, 2}, 34},          // defland: 168
		{[]int{13, 4, 2}, 60},            // r75 cap (no past-the-cap axis): 104
		{[]int{3, 4, 3}, 15},             // rev4g roots: 36
		{[]int{3, 2, 2, 2, 2, 2, 2}, 12}, // empty base: 192
	} {
		got := len(Cases(c.sizes, nil))
		if got > c.most {
			t.Errorf("sizes %v: %d cases, want at most %d", c.sizes, got, c.most)
		}
		t.Logf("sizes %v: %d cases", c.sizes, got)
	}
}

func TestKeepMatchesCases(t *testing.T) {
	sizes := []int{3, 4, 5}
	keep := Keep(sizes, nil)
	n := 0
	each(sizes, func(idx []int) {
		if keep(idx...) {
			n++
		}
	})
	if n != len(Cases(sizes, nil)) {
		t.Fatalf("Keep holds %d tuples, Cases returns %d", n, len(Cases(sizes, nil)))
	}
}
