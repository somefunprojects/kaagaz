package reviewdoc

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// Reviewer (types first, Opus 5.5). The promise: a use is what the changed
// lines show by syntax. A struct field's name and a type parameter's name
// are names syntax tells apart from a type: neither is a use of the
// package's type of that name. Read as uses they make a cycle that is not
// there, and the cycle's source order puts a type before the type it uses.

// Context's field is named Request (its type is net/http's): Context does
// not use Request; Request uses Context. Context comes first.
func TestZZTypesFirstFieldNameIsNoUse(t *testing.T) {
	files := map[string][]string{
		"p/z.go": {`import "net/http"`, "type Request struct{ ctx *Context }", "type Context struct{ Request *http.Request }"},
	}
	rows := tfOpen(t, tfVer(1, files), tfVer(2, files))
	tfBefore(t, rows, "p/z.go:type Context", "p/z.go:type Request")
}

// Set's type parameter is named T: Set does not use the package's T; T
// uses Set. Set comes first.
func TestZZTypesFirstTypeParamIsNoUse(t *testing.T) {
	files := map[string][]string{
		"p/z.go": {"type T struct{ s Set[int] }", "type Set[T comparable] map[T]struct{}"},
	}
	rows := tfOpen(t, tfVer(1, files), tfVer(2, files))
	tfBefore(t, rows, "p/z.go:type Set", "p/z.go:type T")
}

// usedFirst on random graphs (self-uses, duplicates, cycles): every node
// once; a node after every node it uses outside its own cycle; a cycle's
// members together; the same order twice.
func TestZZTypesFirstUsedFirstRandom(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for range 3000 {
		n := rng.IntN(12)
		uses := make([][]int, n)
		for i := range uses {
			for range rng.IntN(4) {
				uses[i] = append(uses[i], rng.IntN(max(n, 1)))
			}
		}
		out := usedFirst(n, uses)
		if again := usedFirst(n, uses); !slices.Equal(out, again) {
			t.Fatalf("not deterministic: %v then %v", out, again)
		}
		if len(out) != n {
			t.Fatalf("%d of %d out: %v (uses %v)", len(out), n, out, uses)
		}
		at := make([]int, n)
		for i := range at {
			at[i] = -1
		}
		for p, v := range out {
			if at[v] >= 0 {
				t.Fatalf("%d twice: %v", v, out)
			}
			at[v] = p
		}
		comp, comps := sccs(n, uses)
		for i, us := range uses {
			for _, u := range us {
				if comp[i] != comp[u] && at[u] > at[i] {
					t.Fatalf("%d uses %d but comes first: %v (uses %v)", i, u, out, uses)
				}
			}
		}
		for _, m := range comps {
			lo, hi := n, -1
			for _, v := range m {
				lo, hi = min(lo, at[v]), max(hi, at[v])
			}
			if hi-lo+1 != len(m) {
				t.Fatalf("cycle %v split: %v", m, out)
			}
		}
	}
}
