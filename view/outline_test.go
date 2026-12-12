package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

const outlineSrc = `package a

import "fmt"

// Width is documented.
func Width() int {
	return 1
}

type Box[K comparable] struct {
	k K
}

func (b *Box[K]) Width() int { return 0 }

var x = fmt.Sprint()

type Größe int

func (Größe) Breite() {}

func ( g  * Größe ) Höhe() {}
`

func outlineAt(t *testing.T, src string) *harness {
	t.Helper()
	x := newHarness(t, src)
	x.doc.Path = "a.go"
	x.frame()
	return x
}

func (x *harness) caretOn(line int) {
	off := x.ed.text.LineStart(line)
	x.ed.setSel(0, selection.Caret(off))
}

// The crumb names the top-level declaration whose lines hold the caret:
// none on the package clause, an import, a doc comment, between
// declarations; a var by its names; a method with its receiver's type, without its
// star or type parameters.
func TestDeclAtCaret(t *testing.T) {
	x := outlineAt(t, outlineSrc)
	want := map[int]string{0: "", 2: "", 4: "", 5: "func Width", 6: "func Width", 7: "func Width", 8: "",
		9: "type Box", 10: "type Box", 13: "func (Box) Width", 14: "", 15: "var x", 16: "", 17: "type Größe", 19: "func (Größe) Breite", 21: "func (Größe) Höhe"}
	for line, w := range want {
		x.caretOn(line)
		got, ok := x.ed.DeclAtCaret()
		if got != w || ok != (w != "") {
			t.Errorf("line %d: %q %v, want %q", line, got, ok, w)
		}
	}
	x.caretOn(13)
	es, _, at, _, ok := x.ed.Outline()
	var labels []string
	for _, e := range es {
		labels = append(labels, e.Label)
		if !strings.HasPrefix(x.ed.text.Slice(e.Off, x.ed.text.Len()).String(), strings.Fields(e.Label)[0]) {
			t.Errorf("%q does not start at its keyword's line", e.Label)
		}
	}
	if !ok || at != 2 || strings.Join(labels, "|") != "func Width|type Box|func (Box) Width|var x|type Größe|func (Größe) Breite|func (Größe) Höhe" {
		t.Fatalf("outline %q, at %d", labels, at)
	}
}

// Not Go, or a file that does not parse past a point: no crumb past it.
func TestDeclAtCaretOtherFiles(t *testing.T) {
	x := newHarness(t, outlineSrc)
	x.doc.Path = "a.txt"
	x.frame()
	x.caretOn(5)
	if s, ok := x.ed.DeclAtCaret(); ok {
		t.Fatalf("a .txt file has %q", s)
	}
	if _, _, _, _, ok := x.ed.Outline(); ok {
		t.Fatal("a .txt file has an outline")
	}
	broken := strings.Replace(outlineSrc, "type Box[K comparable] struct {", "type Box[K comparable] struct {{{", 1)
	x = outlineAt(t, broken)
	x.caretOn(5)
	if s, _ := x.ed.DeclAtCaret(); s != "func Width" {
		t.Fatalf("before the error: %q", s)
	}
	x.caretOn(19)
	if s, ok := x.ed.DeclAtCaret(); ok {
		t.Fatalf("past the error: %q", s)
	}
}

func TestRecvType(t *testing.T) {
	for line, want := range map[string]string{
		"func (b *Box[K, V]) W() {": "Box", "func (Box) W()": "Box", "func(*Box)W()": "Box",
		"func (": "…", "func (b *pkg.T) W()": "…", "func ()": "…",
	} {
		if got := recvType(line); got != want {
			t.Errorf("%q: %q, want %q", line, got, want)
		}
	}
}
