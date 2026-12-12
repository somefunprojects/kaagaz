package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Reviewer, be-enter fix round (1137e641). The unit is now worked out from
// the text at the first enter, tab, indent or outdent after any new
// revision; each enter is a new revision.

// DECISIONS E5 says the unit "reads up to 2000 lines and stops at 100
// indented ones: under a millisecond on a 100k-line file". A file whose
// first 2000 lines have no indentation (prose, a Markdown document, a CSV,
// a log) never reaches 100 indented lines, so every enter reads all 2000
// through the rope: measured 12-38 ms per enter on this machine (load
// ~20 on 12 cores; 21 ms in a quiet benchmark of unit() alone), more than
// a frame, on every press, because each enter is a new revision. The
// person sees the editor stutter on each Return in a long note.
// The best of ten presses must take under 2 ms (twice the promise, for a
// loaded machine).
func TestZZRev2EnterCostInAFlatFile(t *testing.T) {
	loadbudget.Watch(t)
	for _, c := range []struct{ name, line string }{
		{"prose", "The quick brown fox jumps over the lazy dog, and then some more words follow here.\n"},
		{"one-space lines", " " + strings.Repeat("y", 60) + "\n"}, // never counted as indented
	} {
		t.Run(c.name, func(t *testing.T) {
			src := strings.Repeat(c.line, 3000) + "f("
			x := newHarnessDoc(t, func(o buffer.Options) *Document { d := NewDocument(src, o); d.Path = "notes.md"; return d })
			x.setSel(0, selection.Caret(len(src)))
			best := time.Hour
			for range 10 {
				t0 := time.Now()
				x.do("edit.newline")
				best = min(best, time.Since(t0))
				x.typ("(")
			}
			if best > loadbudget.Budget(2*time.Millisecond) {
				t.Fatalf("enter after a new revision takes %v at best in a %d-line %s file; the promise is under a millisecond", best, 3000, c.name)
			}
		})
	}
}

// The detection stops at 100 indented lines. Where those lines are a
// docstring, a usage text or a cgo preamble and the code after it indents
// otherwise, enter after an opener and the tab key use the first part's
// step. The old rule (smallest run) got the Python case right; the new one
// gets it wrong (seen in real files: fontTools/misc/transform.py gives 8
// for a 4-space file, codemirror's view/src/editorview.ts gives 8 for a
// 2-space one, golang.org/x/tools cmd/callgraph/main.go gives 2 spaces for
// a gofmt'd Go file). VS Code reads up to 10000 lines. The person sees
// eight spaces typed by tab in a four-space Python file, two spaces in Go.
func TestZZRev2UnitPastTheFirstHundredIndentedLines(t *testing.T) {
	var py strings.Builder
	py.WriteString("\"\"\"Affine transforms.\n\nExamples:\n\n")
	for i := range 35 { // a docstring of doctests: text at 0, examples at 8
		py.WriteString("Example " + string(rune('a'+i%26)) + ":\n")
		py.WriteString("        >>> t = Transform(2, 0)\n        >>> t.transformPoint((1, 1))\n        (2, 1)\n")
	}
	py.WriteString("\"\"\"\n\n\nclass Transform:\n")
	for range 60 {
		py.WriteString("    def m(self, other):\n        if other:\n            return other\n        return self\n\n")
	}

	var gosrc strings.Builder
	gosrc.WriteString("package main\n\nimport (\n\t\"flag\"\n\t\"fmt\"\n)\n\nconst Usage = `callgraph: display the call graph.\n\nUsage:\n\n")
	for range 80 { // a usage text indented by two, as cmd/callgraph's
		gosrc.WriteString("  callgraph [-algo=static|cha|rta] [-test] package...\n")
	}
	gosrc.WriteString("`\n\n")
	for range 60 {
		gosrc.WriteString("func f() {\n\tif x {\n\t\treturn\n\t}\n}\n\n")
	}

	for _, c := range []struct{ name, src, path, want string }{
		{"python", py.String(), "transform.py", "    "},
		{"go", gosrc.String(), "main.go", "\t"},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := newHarnessDoc(t, func(o buffer.Options) *Document { d := NewDocument(c.src+"z = f(", o); d.Path = c.path; return d })
			if got := enterAtEnd(x); got != c.want {
				t.Errorf("enter after \"(\" at the end of the file: new line %q, want %q (the unit of the code below the first part)", got, c.want)
			}
		})
	}
}

// A Makefile whose variables run on over continuation lines aligned with
// spaces, with fewer recipe lines than those: the unit is seven spaces, so
// tab at the start of a recipe line types spaces and make stops with
// "missing separator". Recipes must start with a tab; the name says it is
// a Makefile (the default for one without indentation is a tab already).
// Pre-existing (the old rule gave seven too); the fix round reworked the
// rule and kept the name only for files with no indentation.
func TestZZRev2MakefileRecipeTabIsATab(t *testing.T) {
	src := "OBJS = main.o \\\n       util.o \\\n       io.o \\\n       net.o\n\nprog: $(OBJS)\n\t$(CC) -o $@ $(OBJS)\n\ntest: prog\n"
	x := newHarnessDoc(t, func(o buffer.Options) *Document { d := NewDocument(src, o); d.Path = "Makefile"; return d })
	x.setSel(0, selection.Caret(len(src)))
	x.do("edit.tab")
	x.wantText(src + "\t")
}

// Outdent in a four-space file of a line indented by six (a continuation
// lined up by two): VS Code's outdent goes back to the previous stop (4),
// this takes a whole unit (2), off the grid. Pre-existing; the brief asks
// for "outdent removing the right amount".
func TestZZRev2OutdentGoesToThePreviousStop(t *testing.T) {
	src := "class A {\n    f() {\n        return a\n    }\n}\nx = g(1,\n      2)\n"
	x := newHarnessDoc(t, func(o buffer.Options) *Document { d := NewDocument(src, o); d.Path = "a.ts"; return d })
	at := strings.Index(src, "      2)")
	x.setSel(0, selection.Caret(at+6))
	x.do("edit.outdent")
	x.wantText(strings.Replace(src, "      2)", "    2)", 1))
}

// Enter in multibuffer excerpts of two files with different units: each
// takes its own file's unit (promise 2), and the closer goes below inside
// the window.
func TestZZRev2EnterInExcerptsOfTwoFiles(t *testing.T) {
	a := NewDocument("package a\n\nfunc A() {\n\tif x {}\n\treturn\n}\n", buffer.Options{})
	a.Path = "a.go"
	b := NewDocument("def g():\n    x = 1\n    y = f()\n    return y\n", buffer.Options{})
	b.Path = "b.py"
	ia, _ := excerptOf(t, 11, a, offOfLine(a, 4), offOfLine(a, 5))
	ib, _ := excerptOf(t, 21, b, offOfLine(b, 3), offOfLine(b, 4))
	x := newListHarness(t,
		headItem(10, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}), ia,
		headItem(20, HeadFile, HeadCell{Role: CellPath, Text: "b.py"}), ib)

	x.l.FocusItem(x.h, 21)
	at := strings.Index(b.Buf.Snapshot().Text().String(), "f()") + 2
	x.l.EditorOf(21).SelectRange(x.h, at, at)
	x.frame()
	x.key(port.KeyEnter, 0)
	if got, want := b.Buf.Snapshot().Text().String(), "def g():\n    x = 1\n    y = f(\n        \n    )\n    return y\n"; got != want {
		t.Errorf("b.py after enter in its excerpt: %q, want %q", got, want)
	}

	x.l.FocusItem(x.h, 11)
	at = strings.Index(a.Buf.Snapshot().Text().String(), "{}") + 1
	x.l.EditorOf(11).SelectRange(x.h, at, at)
	x.frame()
	x.key(port.KeyEnter, 0)
	if got, want := a.Buf.Snapshot().Text().String(), "package a\n\nfunc A() {\n\tif x {\n\t\t\n\t}\n\treturn\n}\n"; got != want {
		t.Errorf("a.go after enter in its excerpt: %q, want %q", got, want)
	}
	x.typ("y")
	if got := a.Buf.Snapshot().Text().String(); !strings.Contains(got, "{\n\t\ty\n\t}") {
		t.Errorf("typed after: the caret is not on the indented line: %q", got)
	}
}
