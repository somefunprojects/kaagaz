package godecl

import (
	"fmt"
	"go/parser"
	"go/token"
	"math/rand/v2"
	"strings"
	"testing"
)

// Lines are lines of the text (split at '\n'), whatever //line directives
// in it say: a generated file (goyacc, cgo, templ) carries them, and the
// band must pin the line it reads, not the line a directive claims.
func TestRevStickyLineDirective(t *testing.T) {
	src := "package p\n\n//line gen.y:500\nfunc F() {\n\tprintln(1)\n\tprintln(2)\n}\n\n/*line other.y:90:1*/func G() {\n\tprintln(3)\n}\n"
	got := Parse([]byte(src))
	want := []Decl{{"func", "F", 3, 6}, {"func", "G", 8, 10}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("Parse = %+v, want %+v (lines of the text)", got, want)
	}
	var m Memo
	d, ok := m.Enclosing(1, func() []byte { return []byte(src) }, 5, lineEnd([]byte(src), 5))
	if !ok || d.Line != 3 {
		t.Fatalf("Enclosing(line 5) = %+v %v, want F at line 3", d, ok)
	}
}

// A window may end inside an interpreted string or a rune literal of a
// declaration longer than the window: that is the window's cut, not an
// error of the text, and the memo must widen and go on, as it does for raw
// strings and block comments. A valid file must give the same answer
// windowed as whole.
func TestRevStickyWindowCutsAString(t *testing.T) {
	var b strings.Builder
	b.WriteString("package p\n\nfunc F() {\n")
	for i := range 200 {
		fmt.Fprintf(&b, "\tprintln(\"a string literal of some length, number %d\", 'x', '\\n')\n", i)
	}
	b.WriteString("}\n\nfunc G() {\n\tprintln(1)\n}\n")
	src := []byte(b.String())
	if _, err := parser.ParseFile(token.NewFileSet(), "", src, 0); err != nil {
		t.Fatal("the text should parse")
	}
	// every query line inside F with the default window: one of them cuts in a string
	var bad []int
	for line := 3; line < 203; line++ {
		var m Memo
		d, ok := m.Enclosing(1, func() []byte { return src }, line, lineEnd(src, line))
		if !ok || d.Name != "F" {
			bad = append(bad, line)
		}
	}
	if len(bad) > 0 {
		t.Fatalf("a valid file, lines in F with no declaration found (window %d): %d of 200, first lines %v", window, len(bad), bad[:min(5, len(bad))])
	}
}

// The same, randomised: texts with interpreted strings and runes, every
// window size, every query line; a valid text answers as a full parse.
func TestRevStickyWindowsWithStrings(t *testing.T) {
	defer func(w int) { window = w }(window)
	for seed := range 40 {
		r := rand.New(rand.NewPCG(uint64(seed), 11))
		var b strings.Builder
		b.WriteString("package p\n\n")
		for i := range 3 + r.IntN(8) {
			fmt.Fprintf(&b, "func F%d() {\n", i)
			for j := range r.IntN(30) {
				fmt.Fprintf(&b, "\ts := \"str %d %d with words in it\"; _ = s; _ = '%c'\n", i, j, 'a'+r.IntN(26))
			}
			b.WriteString("}\n\n")
		}
		src := []byte(b.String())
		want := reference(src)
		window = []int{1, 5, 13, 40, 200, 1 << 10}[seed%6]
		lines := strings.Count(string(src), "\n") + 1
		for line := range lines {
			var m Memo
			got, ok := m.Enclosing(1, func() []byte { return src }, line, lineEnd(src, line))
			w, wok := Enclosing(want, line)
			if ok != wok || got != w {
				t.Fatalf("seed %d window %d line %d: memo %+v %v, full parse %+v %v", seed, window, line, got, ok, w, wok)
			}
		}
	}
}
