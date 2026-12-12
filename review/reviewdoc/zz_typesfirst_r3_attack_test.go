package reviewdoc

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/review/gounits"
)

// Reviewer r3 (Opus 5.5): the brief's attack list, as guards.

// An enum whose type is declared in another file of the package: the type
// first, though the enum's file sorts before it.
func TestZZTypesFirstR3EnumTypeInOtherFile(t *testing.T) {
	files := map[string][]string{
		"p/e.go": {"const ( KA Kind = iota; KB )"},
		"p/k.go": {"type Kind int"},
		"p/m.go": {"func Main() { println(KB) }"},
	}
	rows := tfOpen(t, tfVer(1, files), tfVer(2, files))
	want := []string{"p/k.go:type Kind", "p/e.go:const KA,KB", "p/m.go:func Main"}
	if !slices.Equal(rows, want) {
		t.Fatalf("%q, want %q", rows, want)
	}
}

// One package clause (x) in two directories of a section: a bare T in
// a/x is not b/x's T, so A keeps source order before it.
func TestZZTypesFirstR3SameNameTwoDirsSamePkgClause(t *testing.T) {
	ver := func(v int) tree {
		return tree{
			"a/x/a.go": goFile("x", fmt.Sprintf("type A struct{ t T } // %d", v)),
			"b/x/t.go": goFile("x", fmt.Sprintf("type T struct{ n int } // %d", v)),
		}
	}
	rows := tfOpen(t, ver(1), ver(2))
	want := []string{"a/x/a.go:type A", "b/x/t.go:type T"}
	if !slices.Equal(rows, want) {
		t.Fatalf("%q, want %q", rows, want)
	}
}

// Generics: a type parameter named like a package type is no use of it
// (List, I keep source order before T); an instantiation is a use of the
// generic type and of its arguments (U after List and T).
func TestZZTypesFirstR3Generics(t *testing.T) {
	files := map[string][]string{
		"p/a.go": {"type List[T any] struct{ next *List[T]; v T }"},
		"p/b.go": {"type I[T any] interface{ M(T) T }"},
		"p/c.go": {"type T struct{ n int }"},
		"p/d.go": {"type U struct{ l List[T] }"},
	}
	rows := tfOpen(t, tfVer(1, files), tfVer(2, files))
	want := []string{"p/a.go:type List", "p/b.go:type I", "p/c.go:type T", "p/d.go:type U"}
	if !slices.Equal(rows, want) {
		t.Fatalf("%q, want %q", rows, want)
	}
}

// A deleted type used by a deleted type in another (deleted) file.
func TestZZTypesFirstR3DeletedUsesDeletedOtherFile(t *testing.T) {
	base := tree{
		"p/a.go": goFile("p", "type U struct{ t T }"),
		"p/b.go": goFile("p", "type T struct{ n int }"),
		"p/m.go": goFile("p", "func Main() { println(1) }"),
	}
	target := tree{"p/m.go": goFile("p", "func Main() { println(2) }")}
	rows := tfOpen(t, base, target)
	tfBefore(t, rows, "p/b.go:package+type T", "p/a.go:package+type U")
}

// An agent mid-write: a target that does not parse holds no type; the
// layout keeps every item once (tfHolds) and does not panic.
func TestZZTypesFirstR3BrokenFileMidWrite(t *testing.T) {
	base := tree{
		"p/a.go": goFile("p", "type A struct{ b B }", "func F() { println(1) }"),
		"p/b.go": goFile("p", "type B struct{ n int }"),
	}
	target := tree{
		"p/a.go": []byte("package p\n\ntype A struct{ b B\n\nfunc F() { println(2) }\n"),
		"p/b.go": goFile("p", "type B struct{ n int } // 2"),
	}
	tfOpen(t, base, target)
}

// ByCalls leaves its input as it was (a relayout reads Ranked again) and
// returns every item once.
func TestZZTypesFirstR3LensPure(t *testing.T) {
	files := map[string][]string{
		"p/a.go": {"func Main() { Use() }", "func Use() { var x A; _ = x }"},
		"p/z.go": {"type A struct{ b B }", "type B struct{ n int }"},
	}
	d := openLayout(t, NewMemStore(), tfVer(1, files), tfVer(2, files), false).Doc()
	in := slices.Clone(d.Items)
	out := ByCalls(d.Items)
	if !slices.Equal(in, d.Items) {
		t.Fatal("ByCalls changed its input")
	}
	if len(out) != len(in) {
		t.Fatalf("%d items out, %d in", len(out), len(in))
	}
	for _, it := range in {
		if n := len(slices.DeleteFunc(slices.Clone(out), func(o *Item) bool { return o != it })); n != 1 {
			t.Fatalf("item %v %d times", it.Decls, n)
		}
	}
}

// 2,000 items in one section: 1,000 types in a chain of uses (each used
// by the one before it: the whole block reversed) and 1,000 functions.
func TestZZTypesFirstR3Timing2000(t *testing.T) {
	loadbudget.Watch(t)
	mk := func(n int) []*Item {
		var items []*Item
		for i := range n {
			p := fmt.Sprintf("p/t%04d.go", i)
			fl := &gounits.Flow{Types: []string{fmt.Sprintf("T%d", i)}, Packages: []string{"p"}}
			if i+1 < n {
				fl.TypeRefs = []gounits.TypeRef{{Name: fmt.Sprintf("T%d", i+1), Package: "p"}, {Name: "int", Package: "p"}}
			}
			items = append(items, &Item{OldPath: p, NewPath: p, Header: Header{Title: p}, Decls: []string{"type T"},
				Flow: fl, Excerpts: []Excerpt{{Parts: []Part{{Lines: true, BaseLine: 3, TargetLine: 3}}}}})
			f := fmt.Sprintf("p/f%04d.go", i)
			items = append(items, &Item{OldPath: f, NewPath: f, Header: Header{Title: f}, Decls: []string{"func F"},
				Flow:     &gounits.Flow{Funcs: []string{fmt.Sprintf("F%d", i)}},
				Excerpts: []Excerpt{{Parts: []Part{{Lines: true, BaseLine: 3, TargetLine: 3}}}}})
		}
		return items
	}
	_ = ByCalls(mk(50))
	items := mk(1000)
	start := time.Now()
	out := ByCalls(items)
	elapsed := time.Since(start)
	if len(out) != 2000 || out[0].NewPath != "p/t0999.go" || out[999].NewPath != "p/t0000.go" {
		t.Fatalf("%d items, first %s, 1000th %s", len(out), out[0].NewPath, out[999].NewPath)
	}
	if budget := loadbudget.Budget(100 * time.Millisecond); elapsed > budget {
		t.Fatalf("ByCalls on 2,000 items took %v (budget %v)", elapsed, budget)
	}
	t.Logf("2,000 items: %v", elapsed)
}
