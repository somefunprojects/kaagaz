package view

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func newCommentHarness(t *testing.T, path, text string) *harness {
	return newHarnessDoc(t, func(o buffer.Options) *Document {
		d := NewDocument(text, o)
		d.Path = path
		return d
	})
}

func TestLineCommentTable(t *testing.T) {
	for path, want := range map[string]string{
		"a.go": "//", "x/b.C": "//", "c.tsx": "//", "d.rs": "//", "e.proto": "//", "f.swift": "//",
		"a.py": "#", "b.PY": "#", "s.sh": "#", "c.yml": "#", "d.toml": "#", "Makefile": "#",
		"x/Dockerfile": "#", ".gitignore": "#", "d.go/notes": "", "notes": "", "a.xyz": "", "": "",
		"a.md": "",
	} {
		if got := lineComment(path); got != want {
			t.Errorf("lineComment(%q) = %q, want %q", path, got, want)
		}
	}
}

// One line, caret on its first character: the marker goes before it and
// the caret stays on it; a second toggle gives back the exact text; undo
// and redo restore text and selection.
func TestToggleCommentOneLine(t *testing.T) {
	src := "package a\n\nfunc A() {\n\tx := 1\n}\n"
	x := newCommentHarness(t, "a.go", src)
	c := strings.Index(src, "x :=")
	x.setSel(0, selection.Caret(c))
	x.do("edit.toggleComment")
	x.wantText("package a\n\nfunc A() {\n\t// x := 1\n}\n")
	x.wantSel(strconv.Itoa(c + 3))
	x.do("edit.toggleComment")
	x.wantText(src)
	x.wantSel(strconv.Itoa(c))
	x.do("edit.undo")
	x.wantText("package a\n\nfunc A() {\n\t// x := 1\n}\n")
	x.wantSel(strconv.Itoa(c + 3))
	x.do("edit.undo")
	x.wantText(src)
	x.wantSel(strconv.Itoa(c))
	x.do("edit.redo")
	x.wantText("package a\n\nfunc A() {\n\t// x := 1\n}\n")
	if !x.doc.Modified() {
		t.Error("not marked unsaved")
	}
}

// A selection over indented and blank lines that ends at the start of a
// line: the marker at the smallest indentation, blank lines (empty or only
// blanks) untouched, the line the selection ends at untouched; reversed
// the same.
func TestToggleCommentSelection(t *testing.T) {
	src := "func A() {\n\tif x {\n\t\ty()\n\n\t\t\n\t}\n\tz()\n}\n"
	want := "func A() {\n\t// if x {\n\t// \ty()\n\n\t\t\n\t// }\n\tz()\n}\n"
	a, b := strings.Index(src, "\tif"), strings.Index(src, "\tz()")
	for _, c := range []struct {
		r          selection.Range
		was, after string
	}{
		{selection.Range{Anchor: a, Head: b}, fmt.Sprintf("%d>%d", a, b), fmt.Sprintf("%d>%d", a, b+9)},
		{selection.Range{Anchor: b, Head: a}, fmt.Sprintf("%d<%d", b, a), fmt.Sprintf("%d<%d", b+9, a)},
	} {
		x := newCommentHarness(t, "a.go", src)
		x.setSel(0, c.r)
		x.do("edit.toggleComment")
		x.wantText(want)
		x.wantSel(c.after) // still lines 1 to 5, ending at the start of "\tz()"
		x.do("edit.toggleComment")
		x.wantText(src)
		x.wantSel(c.was)
		x.do("edit.undo")
		x.wantSel(c.after)
		x.do("edit.undo")
		x.wantText(src)
		x.wantSel(c.was)
	}
}

// Mixed lines are all commented; all commented (with or without a space
// after the marker) are uncommented.
func TestToggleCommentMixedAndCommented(t *testing.T) {
	src := "// a\nb\n\t//c\n//d\n"
	x := newCommentHarness(t, "a.go", src)
	x.do("select.all")
	x.do("edit.toggleComment")
	x.wantText("// // a\n// b\n// \t//c\n// //d\n")
	x.wantSel("0>" + strconv.Itoa(len(src)+12)) // a selection from a line start keeps covering the marker
	x.do("edit.toggleComment")
	x.wantText(src)
	x.wantSel("0>" + strconv.Itoa(len(src)))

	y := newCommentHarness(t, "a.go", "//x\n  //y\n\n// z\n")
	y.do("select.all")
	y.do("edit.toggleComment")
	y.wantText("x\n  y\n\nz\n")
}

// Several cursors: on one line it is commented once; on different lines
// each, as one undo step.
func TestToggleCommentCursors(t *testing.T) {
	x := newCommentHarness(t, "a.go", "a := a\nb\nc\n")
	x.setSel(1, selection.Range{Anchor: 0, Head: 1}, selection.Range{Anchor: 5, Head: 6})
	x.do("edit.toggleComment")
	x.wantText("// a := a\nb\nc\n")
	x.wantSel("0>4 8>9*")
	x.setSel(0, selection.Caret(1), selection.Caret(10), selection.Caret(12))
	x.do("edit.toggleComment") // lines 0 (commented), 1 and 2: mixed
	x.wantText("// // a := a\n// b\n// c\n")
	x.wantSel("4* 16 21")
	x.do("edit.undo")
	x.wantText("// a := a\nb\nc\n")
	x.wantSel("1* 10 12")
}

// CRLF stays CRLF; non-ASCII text; a .py file; the last line without a
// newline; an empty file; an unknown kind of file.
func TestToggleCommentEdges(t *testing.T) {
	crlf := "package a\r\n\r\nfunc A() {\r\n\tx := 1\r\n}"
	x := newCommentHarness(t, "a.go", crlf)
	x.do("select.all")
	x.do("edit.toggleComment")
	x.wantText("// package a\r\n\r\n// func A() {\r\n// \tx := 1\r\n// }")
	x.do("edit.toggleComment")
	x.wantText(crlf)

	py := "ünï\n  çé = 1\n"
	y := newCommentHarness(t, "a.py", py)
	y.setSel(0, selection.Caret(2)) // after "ü"
	y.do("edit.toggleComment")
	y.wantText("# ünï\n  çé = 1\n")
	y.wantSel("4")
	y.do("select.all")
	y.do("edit.toggleComment") // mixed
	y.wantText("# # ünï\n#   çé = 1\n")
	y.do("edit.toggleComment")
	y.wantText("# ünï\n  çé = 1\n")

	// the look at a line's first bytes for the marker never cuts a character
	nu := newCommentHarness(t, "a.go", "éé\n\t日本\n")
	nu.do("select.all")
	nu.do("edit.toggleComment")
	nu.wantText("// éé\n// \t日本\n")
	nu.do("edit.toggleComment")
	nu.wantText("éé\n\t日本\n")

	z := newCommentHarness(t, "a.go", "a\nb")
	z.setSel(0, selection.Caret(3))
	z.do("edit.toggleComment")
	z.wantText("a\n// b")
	z.wantSel("6")

	long := strings.Repeat("\t", 300) // past the first look at a line's head
	w := newCommentHarness(t, "a.go", long+"\n"+long+"x\n")
	w.do("select.all")
	w.do("edit.toggleComment")
	w.wantText(long + "\n" + long + "// x\n")
	w.do("edit.toggleComment")
	w.wantText(long + "\n" + long + "x\n")

	// every touched line blank: commented at its own indentation (VS Code)
	e := newCommentHarness(t, "a.go", "")
	e.do("edit.toggleComment")
	e.wantText("// ")
	e.wantSel("3")
	e.do("edit.toggleComment")
	e.wantText("")
	bl := newCommentHarness(t, "a.py", "a\n    \n\t\nb\n")
	bl.setSel(0, selection.Caret(4)) // in the middle of line 1's blanks
	bl.do("edit.toggleComment")
	bl.wantText("a\n    # \n\t\nb\n")
	bl.wantSel("4")
	bl.do("edit.toggleComment")
	bl.wantText("a\n    \n\t\nb\n")
	bl.setSel(0, selection.Range{Anchor: 2, Head: 9}) // lines 1 and 2, both blank
	bl.do("edit.toggleComment")
	bl.wantText("a\n #    \n\t# \nb\n") // the smallest of their indentations
	bl.wantSel("2>13")
	bl.do("edit.toggleComment")
	bl.wantText("a\n    \n\t\nb\n")

	for _, name := range []string{"a.xyz", "notes"} {
		u := newCommentHarness(t, name, "a\nb\n")
		u.do("select.all")
		if res, _ := u.ed.Exec(u.host, "edit.toggleComment", Args{}); res != Failed {
			t.Errorf("%s: result %v", name, res)
		}
		u.wantText("a\nb\n")
		if u.ed.msg != "no line comment known for this kind of file" {
			t.Errorf("%s: message %q", name, u.ed.msg)
		}
		u.do("edit.undo")
		u.wantText("a\nb\n")
	}
}

// A read-only view is not changed.
func TestToggleCommentReadOnly(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.go")
	raw := "x\xff\ny\n"
	writeFile(t, p, raw, 0o644)
	x := openFile(t, filestore.Local{}, p)
	before := x.text()
	x.do("select.all")
	x.do("edit.toggleComment")
	x.wantText(before)
	if x.doc.Modified() {
		t.Error("marked unsaved")
	}
}

// Selections touching line starts, with several cursors, for both edits at
// line heads (toggleComment and indentLines share keepLines): a selection
// ending at the start of a line another cursor changes keeps ending there;
// one starting where text goes in keeps covering it.
func TestKeepLinesAtLineStarts(t *testing.T) {
	x := newCommentHarness(t, "a.go", "a\nb\nc\n")
	x.setSel(1, selection.Range{Anchor: 2, Head: 0}, selection.Range{Anchor: 2, Head: 4})
	x.do("edit.toggleComment")
	x.wantText("// a\n// b\nc\n")
	x.wantSel("5<0 5>10*")
	x.do("edit.toggleComment")
	x.wantText("a\nb\nc\n")
	x.wantSel("2<0 2>4*")
	x.do("edit.undo")
	x.wantSel("5<0 5>10*")
	x.do("edit.undo")
	x.wantText("a\nb\nc\n")
	x.wantSel("2<0 2>4*")

	y := newCommentHarness(t, "a.go", "a\nb\n")
	y.setSel(0, selection.Range{Anchor: 0, Head: 2}, selection.Caret(3))
	y.do("edit.indent")
	y.wantText("\ta\n\tb\n")
	y.wantSel("0>3* 5") // ends at the start of line 1, as before
}
