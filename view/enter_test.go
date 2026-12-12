package view

import (
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// enterAt puts a caret at the first "|" of text (removed) and presses enter.
func enterAt(t *testing.T, text string) *harness {
	t.Helper()
	i := indexOf(text, "|")
	x := newHarness(t, text[:i]+text[i+1:])
	x.setSel(0, selection.Caret(i))
	x.do("edit.newline")
	return x
}

func indexOf(s, sub string) int {
	if i := strings.Index(s, sub); i >= 0 {
		return i
	}
	panic("no " + sub + " in " + s)
}

// wantAt checks the text, with "|" where the only caret is.
func (x *harness) wantAt(want string) {
	x.t.Helper()
	i := indexOf(want, "|")
	x.wantText(want[:i] + want[i+1:])
	x.wantSel(strconv.Itoa(i))
}

func TestEnterAfterOpener(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		// one more level after { ( [, trailing blanks ignored (and kept)
		{"\tif x {|\n\ty\n", "\tif x {\n\t\t|\n\ty\n"},
		{"\tf(|\n\ty\n", "\tf(\n\t\t|\n\ty\n"},
		{"\ta := [|\n\ty\n", "\ta := [\n\t\t|\n\ty\n"},
		{"\tif x {  \t|\n\ty\n", "\tif x {  \t\n\t\t|\n\ty\n"},
		// caret between opener and closer: the closer on its own line
		{"\tf{|}\n\ty\n", "\tf{\n\t\t|\n\t}\n\ty\n"},
		{"\tf(|)\n\ty\n", "\tf(\n\t\t|\n\t)\n\ty\n"},
		{"\tf[|]\n\ty\n", "\tf[\n\t\t|\n\t]\n\ty\n"},
		{"\tf{ | }\n\ty\n", "\tf{ \n\t\t|\n\t}\n\ty\n"},  // blanks before the caret stay, after it go
		{"\tf{{|}}\n\ty\n", "\tf{{\n\t\t|\n\t}}\n\ty\n"}, // only the inner pair splits
		{"\tf(|]\n\ty\n", "\tf(\n\t\t|]\n\ty\n"},         // not its closer: no split
		{"\tf{|} x\n\ty\n", "\tf{\n\t\t|\n\t} x\n\ty\n"},
		// non-ASCII before the opener
		{"\té := ü{|}\n\ty\n", "\té := ü{\n\t\t|\n\t}\n\ty\n"},
		// no extra level anywhere else
		{"\tx := 1|\n\ty\n", "\tx := 1\n\t|\n\ty\n"},
		{"\t|{\n\ty\n", "\t\n\t|{\n\ty\n"},       // caret before the opener
		{"|{}\n", "\n|{}\n"},                     // line start
		{"\tf{}|\n\ty\n", "\tf{}\n\t|\n\ty\n"},   // after the pair
		{"\tf{x|}\n\ty\n", "\tf{x\n\t|}\n\ty\n"}, // text between
		{"\t|\n\ty\n", "\t\n\t|\n\ty\n"},         // a blank line stays as it was
		// a file with no indentation: Go defaults to tabs (as the tab key)
		{"f{|}\n", "f{\n\t|\n}\n"},
		// spaces: the file's own width
		{"a:\n    b(|)\n", "a:\n    b(\n        |\n    )\n"},
		{"a:\n  b(|)\n", "a:\n  b(\n    |\n  )\n"},
	} {
		x := enterAt(t, c.in)
		x.wantAt(c.want)
		x.do("edit.undo")
		x.wantAt(c.in)
		x.do("edit.redo")
		x.wantText(stripBar(c.want))
	}
}

func stripBar(s string) string { return strings.Replace(s, "|", "", 1) }

func TestEnterAfterOpenerCRLF(t *testing.T) {
	x := enterAt(t, "a\r\n\tf{|}\r\n")
	x.wantAt("a\r\n\tf{\r\n\t\t|\r\n\t}\r\n")
}

func TestEnterAfterOpenerCursorsAndSelections(t *testing.T) {
	// one caret after {, one not, one between {}: each its own, one undo
	x := newHarness(t, "\tf {\n\tg\n\th{}\n")
	x.setSel(0, selection.Caret(4), selection.Caret(7), selection.Caret(11))
	x.do("edit.newline")
	x.wantText("\tf {\n\t\t\n\tg\n\t\n\th{\n\t\t\n\t}\n")
	x.wantSel("7* 12 19")
	x.do("edit.undo")
	x.wantText("\tf {\n\tg\n\th{}\n")
	x.do("edit.redo")
	x.wantText("\tf {\n\t\t\n\tg\n\t\n\th{\n\t\t\n\t}\n")

	// a selection is replaced; the text before and after it decides
	y := newHarness(t, "\tf{xyz}\n")
	y.setSel(0, selection.Range{Anchor: 3, Head: 6})
	y.do("edit.newline")
	y.wantAt("\tf{\n\t\t|\n\t}\n")
	y.do("edit.undo")
	y.wantText("\tf{xyz}\n")
}

func TestEnterPlain(t *testing.T) {
	x := newHarness(t, "see f(")
	x.ed.PlainEnter = true
	x.setSel(0, selection.Caret(6))
	x.do("edit.newline")
	x.wantText("see f(\n")
}

func TestEnterTwoCaretsInOnePair(t *testing.T) {
	// both carets in the blanks between { and }: each byte goes once, the
	// text stays whole, one undo puts it back
	x := newHarness(t, "\tf{  }\n")
	x.setSel(0, selection.Caret(3), selection.Caret(4))
	x.do("edit.newline")
	x.wantText("\tf{\n\t\t\n\t\n\t\t\n\t}\n")
	x.do("edit.undo")
	x.wantText("\tf{  }\n")
}

func TestEnterLongNonASCIILine(t *testing.T) {
	// the window read beside the caret never cuts a character
	long := strings.Repeat("é", 1500)
	for _, c := range []struct{ in, want string }{
		{long + "{|}" + long, long + "{\n\t|\n}" + long},
		{long + "x|" + long, long + "x\n|" + long},
		{"{" + strings.Repeat(" ", 2000) + "|}", "{" + strings.Repeat(" ", 2000) + "\n|}"}, // blanks past the window
	} {
		x := enterAt(t, c.in)
		x.wantAt(c.want)
	}
}
