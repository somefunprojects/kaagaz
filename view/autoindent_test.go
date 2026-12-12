package view

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Enter's blanks on a line with nothing else (DECISIONS E5a): taken out
// when the caret leaves, never when the person typed there.

// caretXs is the x of every caret the frame paints.
func (x *harness) caretXs() []float32 {
	var out []float32
	for _, f := range x.frame().fills {
		if f.c == x.ed.Theme.You && f.r.Max.X-f.r.Min.X < 2 {
			out = append(out, f.r.Min.X)
		}
	}
	return out
}

func TestAutoIndentArrowAwayEmptiesTheLine(t *testing.T) {
	x := enterAt(t, "func f() {|\n\tx\n}\n")
	x.wantAt("func f() {\n\t|\n\tx\n}\n")
	x.do("cursor.lineDown")
	x.wantText("func f() {\n\n\tx\n}\n")
	// one undo: the state before enter, caret where it was
	x.do("edit.undo")
	x.wantAt("func f() {|\n\tx\n}\n")
	// redo: enter and the removal, as one step
	x.do("edit.redo")
	x.wantText("func f() {\n\n\tx\n}\n")
	x.do("cursor.lineDown")
	x.wantText("func f() {\n\n\tx\n}\n")
}

func TestAutoIndentThreeEnters(t *testing.T) {
	x := enterAt(t, "\tx := 1|\n")
	x.do("edit.newline")
	x.do("edit.newline")
	x.wantAt("\tx := 1\n\n\n\t|\n") // VS Code: only the caret's line keeps its blanks
	x.do("cursor.lineUp")
	x.wantAt("\tx := 1\n\n|\n\n") // up from the end of the blanks: no blanks left anywhere
	// undo the last enter: its line's blanks come back as enter's, so
	// leaving takes them out again; no stray tab
	x.do("edit.undo")
	x.wantAt("\tx := 1\n\n\t|\n")
	x.do("cursor.docStart")
	x.wantText("\tx := 1\n\n\n")
	x.do("edit.undo") // that removal, undone: the blanks back, the caret on them
	x.wantAt("\tx := 1\n\n\t|\n")
	x.do("edit.undo")
	x.wantAt("\tx := 1\n\t|\n")
	x.do("edit.undo")
	x.wantAt("\tx := 1|\n")
}

func TestAutoIndentTypedIsHis(t *testing.T) {
	for _, keys := range [][]string{
		{"type", "delete.charLeft"},        // typed and deleted back
		{"tab"},                            // more blanks, typed
		{"paste"},                          // pasted
		{"type", "cursor.charLeft", "cut"}, // a cut on the line
	} {
		x := enterAt(t, "f {|\n")
		want := "f {\n\t\n"
		for _, k := range keys {
			switch k {
			case "type":
				x.typ(" ")
				want = "f {\n\t \n"
			case "tab":
				x.do("edit.tab")
				want = "f {\n\t\t\n"
			case "paste":
				x.doArgs("edit.paste", Args{Text: " "})
				want = "f {\n\t \n"
			case "cut":
				x.do("select.lineEnd")
				x.do("clipboard.cut")
				want = "f {\n\t\n"
			default:
				x.do(k)
				want = "f {\n\t\n"
			}
		}
		x.do("cursor.docStart")
		x.wantText(want)
	}
}

func TestAutoIndentBetweenBracesThenClick(t *testing.T) {
	x := enterAt(t, "f{|}\nnext\n")
	x.wantAt("f{\n\t|\n}\nnext\n")
	x.click(3, 2, 1, 0)
	x.wantText("f{\n\n}\nnext\n")
}

func TestAutoIndentFromDiskNeverTrimmed(t *testing.T) {
	x := newHarness(t, "\tx\n\t\n\ty\n")
	x.setSel(0, selection.Caret(4)) // end of the line of one tab, from the file
	x.do("cursor.lineDown")
	x.wantText("\tx\n\t\n\ty\n")
	x.setSel(0, selection.Caret(4))
	x.do("edit.newline") // its blanks stay; the new line's are enter's
	x.wantAt("\tx\n\t\n\t|\n\ty\n")
	x.do("cursor.docEnd")
	x.wantText("\tx\n\t\n\n\ty\n")
}

func TestAutoIndentSeveralCursors(t *testing.T) {
	x := newHarness(t, "a {\nb {\nc\n")
	x.setSel(0, selection.Caret(3), selection.Caret(7))
	x.do("edit.newline")
	x.wantText("a {\n\t\nb {\n\t\nc\n")
	if len(x.ed.auto) != 2 {
		t.Fatalf("markers %+v, want one per caret", x.ed.auto)
	}
	x.do("select.collapse") // esc keeps the first: the other line is left
	x.wantText("a {\n\t\nb {\n\nc\n")
	x.do("cursor.docEnd")
	x.wantText("a {\n\nb {\n\nc\n")
	x.do("edit.undo")
	x.wantText("a {\nb {\nc\n")
}

func TestAutoIndentAgentEdits(t *testing.T) {
	// above the line: the marker moves with it
	x := enterAt(t, "one\n\tf {|\n")
	if _, err := x.ed.AgentReplace(0, 0, "zero\n"); err != nil {
		t.Fatal(err)
	}
	x.do("cursor.docStart")
	x.wantText("zero\none\n\tf {\n\n")
	// on the line: the agent's; nothing of it is removed
	x = enterAt(t, "one\n\tf {|\n")
	at := len("one\n\tf {\n")
	if _, err := x.ed.AgentReplace(at, at, "// note"); err != nil {
		t.Fatal(err)
	}
	x.do("cursor.docStart")
	x.wantText("one\n\tf {\n\t\t// note\n") // the agent writes at the revision it saw: after the blanks
}

func TestAutoIndentIMEOnTheLine(t *testing.T) {
	x := enterAt(t, "f {|\n")
	a, b := x.ed.Selection()
	x.ed.ReplaceText(a, b, "k")
	x.ed.SetMarkedRange(a, a+1)
	x.ed.ReplaceText(a, a+1, "漢字")
	x.ed.SetMarkedRange(0, 0)
	x.do("cursor.docStart")
	x.wantText("f {\n\t漢字\n")
	// a composition cancelled back to nothing still typed there
	x = enterAt(t, "f {|\n")
	a, b = x.ed.Selection()
	x.ed.ReplaceText(a, b, "k")
	x.ed.SetMarkedRange(a, a+1)
	x.ed.ReplaceText(a, a+1, "")
	x.ed.SetMarkedRange(0, 0)
	x.do("cursor.docStart")
	x.wantText("f {\n\t\n")
}

func TestAutoIndentNonASCIIWrapped(t *testing.T) {
	x := enterAt(t, "\té := ü{|} 日本語のテキストがとても長い行になります\n")
	x.ed.Wrap = true
	x.frame()
	x.wantAt("\té := ü{\n\t\t|\n\t} 日本語のテキストがとても長い行になります\n")
	x.do("cursor.lineDown")
	x.wantText("\té := ü{\n\n\t} 日本語のテキストがとても長い行になります\n")
}

func TestAutoIndentFocusDoesNothing(t *testing.T) {
	x := enterAt(t, "f {|\n")
	x.ed.Event(x.host, port.FocusEvent{Focused: false})
	x.ed.Event(x.host, port.FocusEvent{Focused: true})
	x.wantAt("f {\n\t|\n")
	x.typ("y")
	x.do("cursor.docStart")
	x.wantText("f {\n\ty\n")
}

// A save writes the text as it is: with the caret on the line, its blanks
// go to disk; leaving afterwards takes them out and the file is modified
// (the dot says so honestly).
func TestAutoIndentSaveOnTheLine(t *testing.T) {
	x, p := autoFile(t, "func f() {\n}\n")
	x.setSel(0, selection.Caret(10))
	x.do("edit.newline")
	if st, why := x.save(false); st != SaveSaved {
		t.Fatalf("save: %v %s", st, why)
	}
	if got := readFile(t, p); got != "func f() {\n\t\n}\n" {
		t.Fatalf("saved %q: a save writes the buffer as it is", got)
	}
	x.wantAt("func f() {\n\t|\n}\n")
	if x.doc.Modified() {
		t.Fatal("modified right after its save")
	}
	x.do("cursor.lineDown")
	x.wantText("func f() {\n\n}\n")
	if !x.doc.Modified() || !x.doc.Unwritten() {
		t.Fatal("the removal after the save is unsaved; the dot must say so")
	}
	x.save(false)
	if got := readFile(t, p); got != "func f() {\n\n}\n" {
		t.Fatalf("saved %q", got)
	}
}

func TestAutoIndentSaveThenUndo(t *testing.T) {
	x, _ := autoFile(t, "func f() {\n}\n")
	x.setSel(0, selection.Caret(10))
	x.do("edit.newline")
	x.save(false)
	x.do("edit.undo")
	x.wantAt("func f() {|\n}\n")
	x.do("edit.redo")
	x.wantText("func f() {\n\t\n}\n")
	x.do("cursor.docStart") // the redone blanks are enter's: leaving takes them out
	x.wantText("func f() {\n\n}\n")
}

// Two views of one file: a save in the other writes the blanks; leaving
// in the first then takes them out as a step of its own when the other
// view's typing made the newest group.
func TestAutoIndentTwoViews(t *testing.T) {
	x, p := autoFile(t, "func f() {\n}\nzzz\n")
	x.setSel(0, selection.Caret(10))
	x.do("edit.newline")
	other := NewEditor(x.doc, port.FontSpec{Family: "Mono", Size: 14})
	y := &harness{t: t, ed: other, doc: x.doc, host: &nopHost{}, now: x.now}
	y.frame()
	y.setSel(0, selection.Caret(len(y.text())))
	y.typ("hello")
	if !other.Doc.Save(false) {
		t.Fatal("save not started")
	}
	x.doc.WaitSave()
	if got := readFile(t, p); got != "func f() {\n\t\n}\nzzz\nhello" {
		t.Fatalf("saved %q", got)
	}
	x.do("cursor.docStart")
	x.wantText("func f() {\n\n}\nzzz\nhello")
	x.do("edit.undo") // the removal alone: hello stays
	x.wantText("func f() {\n\t\n}\nzzz\nhello")
	x.do("edit.undo") // then hello
	x.wantText("func f() {\n\t\n}\nzzz\n")
}

func autoFile(t *testing.T, text string) (*harness, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "a.go")
	writeFile(t, p, text, 0o644)
	return openFile(t, filestore.Local{}, p), p
}

func TestAutoIndentSaveThenType(t *testing.T) {
	x, p := autoFile(t, "func f() {\n}\n")
	x.setSel(0, selection.Caret(10))
	x.do("edit.newline")
	x.save(false)
	x.typ("x")
	x.wantAt("func f() {\n\tx|\n}\n")
	x.save(false)
	if got := readFile(t, p); got != "func f() {\n\tx\n}\n" {
		t.Fatalf("saved %q", got)
	}
	// enter after the save: the new line is indented too, the old empty
	x.setSel(0, selection.Caret(10))
	x.do("edit.newline")
	x.save(false)
	x.do("edit.newline")
	x.wantAt("func f() {\n\n\t|\n\tx\n}\n")
	// undo after save-and-type: back before that enter, never a stray tab
	x.do("edit.undo")
	x.do("edit.undo")
	x.wantText("func f() {\n\tx\n}\n")
}

func TestAutoIndentReload(t *testing.T) {
	x, p := autoFile(t, "func f() {\n}\n")
	x.setSel(0, selection.Caret(10))
	x.do("edit.newline")
	if err := os.WriteFile(p, []byte("func g() {\n\t\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !x.doc.Reload() {
		t.Fatal("reload refused")
	}
	x.doc.WaitSave()
	x.do("cursor.docEnd")
	x.wantText("func g() {\n\t\n}\n") // the file's blanks are not enter's
}
