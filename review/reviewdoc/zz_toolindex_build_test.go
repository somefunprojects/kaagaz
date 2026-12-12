package reviewdoc

// The per-file-side index of review/gounits (tool comments, keys) lives for
// one build of one file: a later build, or another file of equal text,
// never sees it. And the build stays linear in one file's units when the
// file is full of tool comments or of repeated keys.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
)

func toolSignalOf(d *Doc, title string) (found, has bool) {
	for _, it := range d.Items {
		if it.Header.Title == title {
			found = true
			has = has || hasSignal(it, gounits.SigToolComment)
		}
	}
	return found, has
}

func TestToolIndexDoesNotOutliveTheBuild(t *testing.T) {
	base := "package p\n\nfunc A() int {\n\treturn 1\n}\n"
	withTool := "package p\n\n//go:generate x\nfunc A() int {\n\treturn 2\n}\n"
	plain := "package p\n\nfunc A() int {\n\treturn 2\n}\n"
	ledgerOf := func(work string) *ledger.Ledger {
		return build(t, gounits.Split(synth(t, "base0001", tree{"p/a.go": []byte(base)}, tree{"p/a.go": []byte(work)})))
	}
	s := growthOpen(t, NewMemStore(), ledgerOf(withTool))
	if _, has := toolSignalOf(s.Doc(), "p/a.go"); !has {
		t.Fatal("first build: the added //go:generate is not flagged")
	}
	if err := s.ReloadWith(ledgerOf(plain), nil); err != nil {
		t.Fatal(err)
	}
	if found, has := toolSignalOf(s.Doc(), "p/a.go"); !found || has {
		t.Errorf("second build, file changed (tool comment gone): found %v, flagged %v; want found, not flagged", found, has)
	}
	if err := s.ReloadWith(ledgerOf(withTool), nil); err != nil {
		t.Fatal(err)
	}
	if _, has := toolSignalOf(s.Doc(), "p/a.go"); !has {
		t.Error("third build: the tool comment is back and not flagged")
	}
}

func TestToolIndexTwoFilesOfEqualText(t *testing.T) {
	base := "package p\n\nfunc A() int {\n\treturn 1\n}\n\nfunc B() int {\n\treturn 1\n}\n"
	work := "package p\n\n//nolint\nfunc A() int {\n\treturn 2\n}\n\nfunc B() int {\n\treturn 2\n}\n"
	other := "package p\n\nfunc A() int {\n\treturn 2\n}\n\n//nolint\nfunc B() int {\n\treturn 2\n}\n"
	l := build(t, gounits.Split(synth(t, "base0001",
		tree{"p/a.go": []byte(base), "q/a.go": []byte(base), "r/a.go": []byte(base)},
		tree{"p/a.go": []byte(work), "q/a.go": []byte(work), "r/a.go": []byte(other)})))
	d := growthOpen(t, NewMemStore(), l).Doc()
	got := map[string]bool{}
	for _, it := range d.Items {
		got[it.Header.Title+" "+strings.Join(it.Decls, ",")] = hasSignal(it, gounits.SigToolComment)
	}
	want := map[string]bool{"p/a.go func A": true, "p/a.go func B": false, "q/a.go func A": true, "q/a.go func B": false, "r/a.go func A": false, "r/a.go func B": true}
	for k, w := range want {
		if g, ok := got[k]; !ok || g != w {
			t.Errorf("%s: flagged %v (present %v), want %v", k, g, ok, w)
		}
	}
}

// growthRepeated is a Go file of n declarations "var _ = f(i)", each
// with a tool comment when tool, and variant in every value.
func growthRepeated(n, variant int, tool bool) []byte {
	var b strings.Builder
	b.WriteString("package p\n\n")
	for i := 0; i < n; i++ {
		if tool {
			fmt.Fprintf(&b, "//go:noinline %d\n", i)
		}
		fmt.Fprintf(&b, "var _ = f(%d)\n\n", i+variant*100003)
	}
	return []byte(b.String())
}

// Repeated keys in one file: 100 and 200 changed "var _" (pairRepeated
// compared every pair of them, tokenising both each time).
func TestGrowthOneFileRepeatedKeys(t *testing.T) {
	var a [2]uint64
	for i, n := range []int{100, 200} {
		l := build(t, gounits.Split(synth(t, "base0001",
			tree{"p/p.go": growthRepeated(n, 0, false)}, tree{"p/p.go": growthRepeated(n, 1, false)})))
		a[i] = growthAllocs(func() { growthOpen(t, NewMemStore(), l) })
	}
	growthCheck(t, "Open, one file of 100 → 200 changed var _", a[0], a[1])
}

// Tool comments in one file: 100 and 200 changed functions, each with a
// tool comment on both sides.
func TestGrowthOneFileToolComments(t *testing.T) {
	src := func(funcs, variant int) []byte {
		return []byte(strings.ReplaceAll(string(growthGo(funcs, 2, variant)), " does its work.\n", " does its work.\n//go:noinline\n"))
	}
	var a [2]uint64
	for i, n := range []int{100, 200} {
		l := build(t, gounits.Split(synth(t, "base0001", tree{"p/p.go": src(n, 0)}, tree{"p/p.go": src(n, 1)})))
		a[i] = growthAllocs(func() { growthOpen(t, NewMemStore(), l) })
	}
	growthCheck(t, "Open, one file of 100 → 200 changed functions with tool comments", a[0], a[1])
}
