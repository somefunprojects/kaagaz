package reviewdoc

import (
	"fmt"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/gounits"
)

// callOrderOf builds the review of base → target and returns the
// declarations of its items in call order, one string per item (its Decls
// joined, "-" for an item with none), leaving out package and import items.
func callOrderOf(t testing.TB, base, target tree) []string {
	t.Helper()
	s, err := Open(NewMemStore(), build(t, gounits.Split(synth(t, "base1", base, target))), Options{})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range CallOrder(s.Doc().Items) {
		d := strings.Join(it.Decls, "+")
		if d == "package" || d == "import" || d == "package+import" {
			continue
		}
		if d == "" {
			d = "-" + itemPath(it.OldPath, it.NewPath)
		}
		out = append(out, d)
	}
	return out
}

func goFile(pkg string, body ...string) []byte {
	return []byte("package " + pkg + "\n\n" + strings.Join(body, "\n\n") + "\n")
}

// The brief's case (1): main calls a changed handler, which calls a changed
// helper; an unrelated changed function sorts first by path. Call order:
// main, handler, helper, then the unrelated one; the README after.
func TestCallOrderEntryPointThenCalleesDepthFirst(t *testing.T) {
	base := tree{
		"a/aaa.go":       goFile("a", "func Zed() int { return 1 }"),
		"cmd/main.go":    goFile("main", `import "x/srv"`, "func main() { srv.Handle() }"),
		"srv/handler.go": goFile("srv", "func Handle() { helper(0) }"),
		"srv/helper.go":  goFile("srv", "func helper(n int) int { return n }"),
		"README.md":      []byte("old\n"),
	}
	target := base.clone()
	target["a/aaa.go"] = goFile("a", "func Zed() int { return 2 }")
	target["cmd/main.go"] = goFile("main", `import "x/srv"`, "func main() { srv.Handle(); println() }")
	target["srv/handler.go"] = goFile("srv", "func Handle() { helper(1) }")
	target["srv/helper.go"] = goFile("srv", "func helper(n int) int { return n + 1 }")
	target["README.md"] = []byte("new\n")
	got := callOrderOf(t, base, target)
	want := []string{"func main", "func Handle", "func helper", "func Zed", "-README.md"}
	if !slices.Equal(got, want) {
		t.Fatalf("call order %q, want %q", got, want)
	}
}

// Case (2): recursion and mutual recursion end, each item once; a cycle
// no entry point reaches comes after the entry points' trees.
func TestCallOrderRecursionEachOnce(t *testing.T) {
	src := func(v int) tree {
		return tree{"p/p.go": goFile("p",
			fmt.Sprintf("func Entry() { a(%d) }", v),
			fmt.Sprintf("func a(n int) { if n > 0 { a(n - 1); b(%d) } }", v),
			fmt.Sprintf("func b(n int) { a(n + %d) }", v),
			fmt.Sprintf("func c() { d(%d) }", v),
			fmt.Sprintf("func d(int) { c(); _ = %d }", v),
		)}
	}
	got := callOrderOf(t, src(1), src(2))
	want := []string{"func Entry", "func a", "func b", "func c", "func d"}
	if !slices.Equal(got, want) {
		t.Fatalf("call order %q, want %q", got, want)
	}
}

// Case (3), as ruled after review round 1: x.M() is followed only when one
// changed declaration is named M; with two (T.M and U.M) it is not, and
// each M stands as its own entry point. The same on every build.
func TestCallOrderMethodByNameOnlyWhenOne(t *testing.T) {
	src := func(v int, both bool) tree {
		tr := tree{
			"p/z.go": goFile("p", fmt.Sprintf("func Run(x interface{ M() }) { x.M(); _ = %d }", v)),
			"p/t.go": goFile("p", "type T struct{}", fmt.Sprintf("func (T) M() { _ = %d }", v)),
		}
		if both {
			tr["p/u.go"] = goFile("p", "type U struct{}", fmt.Sprintf("func (*U) M() { _ = %d }", v))
		}
		return tr
	}
	if got, want := callOrderOf(t, src(1, false), src(2, false)), []string{"func Run", "func (T) M"}; !slices.Equal(got, want) {
		t.Fatalf("one M: call order %q, want %q", got, want)
	}
	first := callOrderOf(t, src(1, true), src(2, true))
	if want := []string{"func (T) M", "func (U) M", "func Run"}; !slices.Equal(first, want) {
		t.Fatalf("two Ms: call order %q, want %q", first, want)
	}
	for range 5 {
		if again := callOrderOf(t, src(1, true), src(2, true)); !slices.Equal(again, first) {
			t.Fatalf("not deterministic: %q then %q", first, again)
		}
	}
}

// A changed type comes just before the first item placed that mentions
// it, though its file sorts after; one nothing mentions comes after the
// functions.
func TestCallOrderTypeBeforeFirstUser(t *testing.T) {
	src := func(v int) tree {
		return tree{
			"p/a.go": goFile("p", fmt.Sprintf("func Run() { var c Config; use(c); _ = %d }", v), fmt.Sprintf("func use(Config) { _ = %d }", v)),
			"p/z.go": goFile("p", fmt.Sprintf("type Config struct{ N [%d]int }", v), fmt.Sprintf("type Unused struct{ N [%d]int }", v)),
		}
	}
	got := callOrderOf(t, src(1), src(2))
	want := []string{"type Config", "func Run", "func use", "type Unused"}
	if !slices.Equal(got, want) {
		t.Fatalf("call order %q, want %q", got, want)
	}
}

// Tests and generated files keep their sections: code first in call order,
// then the tests in call order, then generated code.
func TestCallOrderKeepsSections(t *testing.T) {
	src := func(v int) tree {
		return tree{
			"p/a.go":      goFile("p", fmt.Sprintf("func Run() { _ = %d }", v)),
			"p/a_test.go": goFile("p", fmt.Sprintf("func TestRun(t *testing.T) { Run(); check(%d) }", v), fmt.Sprintf("func check(int) { _ = %d }", v)),
			"p/gen.go":    []byte(fmt.Sprintf("// Code generated by x. DO NOT EDIT.\n\npackage p\n\nfunc Gen() { Run(); _ = %d }\n", v)),
		}
	}
	got := callOrderOf(t, src(1), src(2))
	want := []string{"func Run", "func TestRun", "func check", "func Gen"}
	if !slices.Equal(got, want) {
		t.Fatalf("call order %q, want %q", got, want)
	}
}

// Case (6): the order is bounded for hundreds of changed functions. It runs
// with the load, off the UI goroutine; this measures the order alone.
func TestCallOrderCost(t *testing.T) {
	callOrderCost(t, 25, 12) // 300 functions
	if !testing.Short() {
		callOrderCost(t, 100, 30) // 3000
	}
}

func callOrderCost(t *testing.T, files, per int) {
	r := rand.New(rand.NewPCG(3, 9))
	mk := func(v int) tree {
		tr := tree{}
		for f := range files {
			var fns []string
			for k := range per {
				var body strings.Builder
				for range r.IntN(4) {
					fmt.Fprintf(&body, "f%d_%d(); ", r.IntN(files), r.IntN(per))
				}
				fns = append(fns, fmt.Sprintf("func f%d_%d() { %s_ = %d }", f, k, body.String(), v))
			}
			tr[fmt.Sprintf("p/f%02d.go", f)] = goFile("p", fns...)
		}
		return tr
	}
	base, target := mk(1), mk(2)
	s, err := Open(NewMemStore(), build(t, gounits.Split(synth(t, "base1", base, target))), Options{})
	if err != nil {
		t.Fatal(err)
	}
	items := s.Doc().Items
	start := time.Now()
	out := CallOrder(items)
	took := time.Since(start)
	if len(out) != len(items) {
		t.Fatalf("%d items in call order, %d in the review", len(out), len(items))
	}
	seen := map[*Item]bool{}
	for _, it := range out {
		if seen[it] {
			t.Fatalf("%v placed twice", it.Decls)
		}
		seen[it] = true
	}
	t.Logf("call order of %d items (%d functions): %v", len(items), files*per, took)
	if took > loadbudget.Budget(2*time.Second) {
		t.Fatalf("call order took %v", took)
	}
}

func TestOrderKeysStableAndUnique(t *testing.T) {
	items := []*Item{
		{NewPath: "a.go", Decls: []string{"func A"}},
		{NewPath: "a.go", Decls: []string{"func A"}},
		{NewPath: "r.md"}, {NewPath: "r.md"},
		{OldPath: "gone.go", Decls: []string{"func G"}},
	}
	keys := OrderKeys(items)
	if len(slices.Compact(slices.Sorted(slices.Values(keys)))) != len(keys) {
		t.Fatalf("keys repeat: %q", keys)
	}
	if !slices.Equal(keys, OrderKeys(items)) {
		t.Fatal("keys differ between two calls")
	}
}
