package diffcore

import (
	"context"
	"math/rand/v2"
	"testing"
)

// lcsLen is the textbook dynamic-programming longest common subsequence.
func lcsLen(a, b []uint32) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for i := range a {
		for j := range b {
			if a[i] == b[j] {
				cur[j+1] = prev[j] + 1
			} else {
				cur[j+1] = max(cur[j], prev[j+1])
			}
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// TestMyersMinimal checks that Myers finds a minimal edit script: its
// unedited elements number exactly the longest common subsequence.
func TestMyersMinimal(t *testing.T) {
	r := rand.New(rand.NewPCG(8, 9))
	for range 20000 {
		a := make([]uint32, r.IntN(30))
		b := make([]uint32, r.IntN(30))
		alpha := 1 + r.IntN(5)
		for i := range a {
			a[i] = uint32(r.IntN(alpha))
		}
		for i := range b {
			b[i] = uint32(r.IntN(alpha))
		}
		var out editList
		m := myers{bud: newBudget(context.Background(), Options{}), out: &out}
		m.diff(a, b, 0, 0)
		kept, ai, bi := 0, 0, 0
		for _, e := range out {
			for ; ai < e.a0; ai, bi = ai+1, bi+1 {
				if a[ai] != b[bi] {
					t.Fatalf("unedited pair a[%d] != b[%d] for %v -> %v: %v", ai, bi, a, b, out)
				}
				kept++
			}
			if e.a0-ai != e.b0-bi {
				t.Fatalf("unequal gap before %v", e)
			}
			ai, bi = e.a1, e.b1
		}
		if len(a)-ai != len(b)-bi {
			t.Fatalf("unequal tail gap for %v -> %v: %v", a, b, out)
		}
		for ; ai < len(a); ai, bi = ai+1, bi+1 {
			if a[ai] != b[bi] {
				t.Fatalf("unedited tail pair differs for %v -> %v: %v", a, b, out)
			}
			kept++
		}
		if want := lcsLen(a, b); kept != want {
			t.Fatalf("Myers kept %d of %v -> %v, LCS is %d: %v", kept, a, b, want, out)
		}
	}
}
