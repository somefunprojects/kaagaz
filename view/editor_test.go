package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
)

func TestTypingIsAHumanTransaction(t *testing.T) {
	x := newHarness(t, "hello\n")
	x.typ("ab")
	x.wantText("abhello\n")
	x.wantSel("2")
	s := x.doc.Buf.Snapshot()
	if s.Rev() != 2 {
		t.Fatalf("rev %d, want one transaction per keystroke", s.Rev())
	}
	for en := range s.Entries(0) {
		if en.Actor != Human {
			t.Errorf("entry %d by actor %d", en.Rev, en.Actor)
		}
	}
}

func TestMoveByGraphemeCluster(t *testing.T) {
	x := newHarness(t, "a👍🏽e\u0301b")
	for _, want := range []string{"1", "9", "12", "13", "13"} {
		x.do("cursor.charRight")
		x.wantSel(want)
	}
	for _, want := range []string{"12", "9", "1", "0", "0"} {
		x.do("cursor.charLeft")
		x.wantSel(want)
	}
	// backspace and delete take a whole cluster
	x.do("cursor.charRight")
	x.do("delete.charRight")
	x.wantText("ae\u0301b")
	x.do("cursor.lineEnd")
	x.do("cursor.charLeft")
	x.do("delete.charLeft")
	x.wantText("ab")
}

func TestCRLFIsOneStop(t *testing.T) {
	x := newHarness(t, "ab\r\ncd")
	x.doN("cursor.charRight", 3)
	x.wantSel("4") // a, b, then over the whole terminator
	x.do("cursor.charLeft")
	x.wantSel("2")
	x.do("edit.newline")
	x.wantText("ab\r\n\r\ncd") // a new line in a CRLF file is CRLF
	x.do("delete.charLeft")
	x.wantText("ab\r\ncd")
	x.do("delete.charRight")
	x.wantText("abcd")
}

func TestMoveByWord(t *testing.T) {
	x := newHarness(t, "foo.bar  baz_1 qux\nnext")
	for _, want := range []string{"3", "4", "7", "14", "18", "19", "23"} {
		x.do("cursor.wordRight")
		x.wantSel(want)
	}
	for _, want := range []string{"19", "18", "15", "9", "4", "3", "0"} {
		x.do("cursor.wordLeft")
		x.wantSel(want)
	}
	x.doN("cursor.wordRight", 3)
	x.do("delete.wordLeft")
	x.wantText("foo.  baz_1 qux\nnext")
}

func TestLineAndDocumentMoves(t *testing.T) {
	x := newHarness(t, "  indented\nsecond\n")
	x.doN("cursor.charRight", 5)
	x.do("cursor.lineStart")
	x.wantSel("2") // first non-blank
	x.do("cursor.lineStart")
	x.wantSel("0")
	x.do("cursor.lineEnd")
	x.wantSel("10")
	x.do("cursor.lineStart")
	x.wantSel("2")
	x.do("cursor.lineEnd")
	x.wantSel("10")
	x.do("cursor.docEnd")
	x.wantSel("18")
	x.do("select.docStart")
	x.wantSel("18<0")
}

func TestPageMoves(t *testing.T) {
	x := newHarness(t, numbered(200))
	x.do("cursor.pageDown")
	x.frame()
	if p := x.ed.pt(x.ed.Selections().Main().Head); p.Line != 18 {
		t.Errorf("caret on line %d after page down, want 18", p.Line)
	}
	if x.ed.TopLine() != 15 { // the view moved a page too, less the three lines of context kept above the caret
		t.Errorf("view at line %d, want 15", x.ed.TopLine())
	}
	x.do("select.pageDown")
	x.frame()
	if r := x.ed.Selections().Main(); x.ed.pt(r.Anchor).Line != 18 || x.ed.pt(r.Head).Line != 36 {
		t.Errorf("shift-page selected %+v", r)
	}
	x.doN("cursor.pageUp", 5)
	x.frame()
	x.wantSel("0")
	if x.ed.TopLine() != 0 {
		t.Errorf("top line %d", x.ed.TopLine())
	}
}

func TestShiftExtends(t *testing.T) {
	x := newHarness(t, "hello world")
	x.doN("select.charRight", 3)
	x.wantSel("0>3")
	x.do("select.wordRight")
	x.wantSel("0>5")
	x.do("cursor.charLeft") // collapses to the selection's start
	x.wantSel("0")
	x.do("cursor.lineEnd")
	x.doN("select.charLeft", 2)
	x.wantSel("11<9")
	x.do("cursor.charRight")
	x.wantSel("11")
	x.do("select.all")
	x.wantSel("0>11")
}

func TestColumnMemory(t *testing.T) {
	x := newHarness(t, "long line here\nx\nanother long line")
	x.doN("cursor.charRight", 10)
	x.do("cursor.lineDown")
	x.wantSel("16")
	x.do("cursor.lineDown")
	x.wantSel("27") // back at column 10: the short line did not eat it
	x.doN("cursor.lineUp", 2)
	x.wantSel("10")
	x.do("cursor.lineDown")
	x.do("cursor.charLeft") // a horizontal move forgets the column
	x.do("cursor.lineDown")
	x.wantSel("17")
}

func TestClicks(t *testing.T) {
	x := newHarness(t, "foo bar baz\nsecond line\n")
	x.click(0, 5.2, 1, 0)
	x.wantSel("5")
	x.click(0, 5.8, 1, 0) // right half of the cell: after the character
	x.wantSel("6")
	x.click(0, 5.2, 2, 0)
	x.wantSel("4>7")
	x.click(0, 5.2, 3, 0)
	x.wantSel("0>12") // the line and its terminator
	x.click(0, 5.2, 1, 0)
	x.click(1, 3.1, 1, port.ModShift)
	x.wantSel("5>15")
	x.click(0, 50, 1, 0) // right of the text: the end of the line
	x.wantSel("11")
}

func TestDrag(t *testing.T) {
	x := newHarness(t, "foo bar baz\nsecond line\n")
	x.press(0, 1.2, 1, 0)
	x.dragTo(1, 3.1)
	x.wantSel("1>15")
	x.dragTo(0, 0)
	x.wantSel("1<0")
	x.release()
	x.dragTo(1, 5) // no button down: nothing
	x.wantSel("1<0")

	x.press(0, 5.2, 2, 0) // a double-click drag extends by words
	x.dragTo(0, 9.5)
	x.wantSel("4>11")
	x.dragTo(0, 1.5)
	x.wantSel("7<0")
	x.release()

	x.press(1, 2, 3, 0) // a triple-click drag extends by lines
	x.dragTo(0, 2)
	x.wantSel("24<0")
	x.release()
}

func TestAltClickAddsCursors(t *testing.T) {
	x := newHarness(t, "aaa\nbbb\nccc\n")
	x.click(0, 1.2, 1, 0)
	x.click(1, 1.2, 1, port.ModAlt)
	x.click(2, 1.2, 1, port.ModAlt)
	x.wantSel("1 5 9*")
	x.typ("X")
	x.wantText("aXaa\nbXbb\ncXcc\n")
	x.wantSel("2 7 12*")
	x.do("delete.charLeft")
	x.wantText("aaa\nbbb\nccc\n")
	x.frame()
	x.click(1, 1.2, 1, port.ModAlt) // on an existing caret: remove it
	x.wantSel("1 9*")
	x.do("select.collapse")
	x.wantSel("1") // the first cursor, not the newest

	x.do("cursor.docStart")
	x.do("select.addCursorBelow") // add a cursor below
	x.do("select.addCursorBelow")
	x.wantSel("0 4 8*")
	x.doN("select.charRight", 2)
	x.wantSel("0>2 4>6 8>10*")
}

func TestAddNextOccurrence(t *testing.T) {
	x := newHarness(t, "foo bar foo baz foo\n")
	x.do("cursor.charRight")
	x.do("select.addNextOccurrence")
	x.wantSel("0>3") // first the word under the caret
	x.do("select.addNextOccurrence")
	x.wantSel("0>3 8>11*")
	x.do("select.addNextOccurrence")
	x.wantSel("0>3 8>11 16>19*")
	x.do("select.addNextOccurrence")
	x.wantSel("0>3 8>11 16>19*")
	if !strings.Contains(x.ed.Message(), "no other occurrence") {
		t.Errorf("message %q", x.ed.Message())
	}
	x.typ("x")
	x.wantText("x bar x baz x\n")

	// the search wraps around
	y := newHarness(t, "ab ab ab")
	y.setSel(0, selection.Range{Anchor: 6, Head: 8})
	y.do("select.addNextOccurrence")
	y.wantSel("0>2* 6>8")
}

func TestIndexInCrossesChunks(t *testing.T) {
	x := newHarness(t, strings.Repeat("abcdefg ", 500)+"needle"+strings.Repeat(" hijk", 500))
	x.ed.sync()
	for from := 0; from < 4000; from += 37 {
		if got := indexIn(x.ed.text, "g needle h", from, x.ed.text.Len()); got != 3998 {
			t.Fatalf("from %d: found at %d", from, got)
		}
	}
	if got := indexIn(x.ed.text, "needle", 0, 4003); got != -1 {
		t.Errorf("found beyond the limit: %d", got)
	}
}

func TestUndoRedoGrouping(t *testing.T) {
	x := newHarness(t, "\n")
	x.typ("abc")
	x.pause(time.Second)
	x.typ("def")
	x.do("edit.undo")
	x.wantText("abc\n") // one burst of typing is one step
	x.wantSel("3")
	x.do("edit.undo")
	x.wantText("\n")
	x.wantSel("0")
	x.do("edit.undo")
	if !strings.Contains(x.ed.Message(), "nothing to undo") {
		t.Errorf("message %q", x.ed.Message())
	}
	x.do("edit.redo")
	x.wantText("abc\n")
	x.do("edit.redo")
	x.wantText("abcdef\n")
	x.do("edit.undo")
	x.typ("X") // a new edit drops the redo
	x.do("edit.redo")
	x.wantText("abcX\n")

	// Enter starts a new step even when typed without a pause
	y := newHarness(t, "")
	y.typ("ab")
	y.do("edit.newline")
	y.typ("cd")
	y.do("edit.undo")
	y.wantText("ab")
}

func TestUndoRestoresSelection(t *testing.T) {
	x := newHarness(t, "aaa\nbbb\nccc\n")
	x.setSel(2, selection.Caret(1), selection.Caret(5), selection.Range{Anchor: 8, Head: 10})
	x.typ("X")
	x.wantText("aXaa\nbXbb\nXc\n")
	x.do("edit.undo")
	x.wantText("aaa\nbbb\nccc\n")
	x.wantSel("1 5 8>10*")
	x.do("edit.redo")
	x.wantSel("2 7 11*")
}

func TestAgentEditIsStaleAndSurvivesHumanUndo(t *testing.T) {
	x := newHarness(t, "one\ntwo\nthree\n")
	x.typ("H")
	x.pause(time.Second)
	seen := x.ed.agent.seen
	head := x.doc.Buf.Snapshot().Rev()
	if seen >= head {
		t.Fatalf("agent saw revision %d, head is %d: its patch would not be stale", seen, head)
	}
	res, err := x.ed.AgentReplace(5, 5, "A\n") // before "two", in head coordinates
	if err != nil || len(res.Conflicts) > 0 {
		t.Fatal(err, res.Conflicts)
	}
	x.wantText("Hone\nA\ntwo\nthree\n")
	en, _ := x.doc.Buf.Snapshot().Entry(res.Rev)
	if en.Actor != Agent || en.Turn == 0 {
		t.Errorf("agent entry: actor %d turn %d", en.Actor, en.Turn)
	}
	x.wantSel("1") // the caret did not move
	x.typ("Z")
	x.wantText("HZone\nA\ntwo\nthree\n")

	x.do("edit.undo")
	x.wantText("Hone\nA\ntwo\nthree\n")
	x.do("edit.undo")
	x.wantText("one\nA\ntwo\nthree\n")
	x.do("edit.undo") // nothing of the human's is left: the agent's text stays
	x.wantText("one\nA\ntwo\nthree\n")
	x.do("edit.redo")
	x.wantText("Hone\nA\ntwo\nthree\n")

	x.do("agent.undoTurn") // undo agent turn: only the agent's text goes
	x.wantText("Hone\ntwo\nthree\n")
	x.do("agent.undoTurn")
	if !strings.Contains(x.ed.Message(), "no agent turn") {
		t.Errorf("message %q", x.ed.Message())
	}
}

func TestF2ThenF4(t *testing.T) {
	x := newHarness(t, numbered(100))
	x.typ("mine ")
	x.do("agent.simulateEdit")
	x.do("agent.simulateEdit")
	if n := strings.Count(x.text(), "// agent edit #"); n != 2 {
		t.Fatalf("%d agent blocks", n)
	}
	if _, warn := x.ed.StatusText(); warn {
		t.Errorf("unexpected warning: %s", x.ed.Message())
	}
	x.do("edit.undo")
	if n := strings.Count(x.text(), "// agent edit #"); n != 2 || strings.Contains(x.text(), "mine") {
		t.Fatalf("cmd-Z: %d agent blocks, text starts %q", n, x.text()[:40])
	}
	x.do("agent.undoTurn")
	x.do("agent.undoTurn")
	x.wantText(numbered(100))
}

func TestUndoRefusedWhenAgentChangedTheSameText(t *testing.T) {
	x := newHarness(t, "x = 1\n")
	x.do("cursor.lineEnd")
	x.typ("23")
	x.pause(time.Second)
	if _, err := x.ed.AgentReplace(5, 6, "99"); err != nil { // the agent rewrites the human's "2"
		t.Fatal(err)
	}
	before := x.text()
	x.do("edit.undo")
	x.wantText(before)
	if !strings.Contains(x.ed.Message(), "Cannot undo:") {
		t.Errorf("message %q", x.ed.Message())
	}
}

func TestClipboard(t *testing.T) {
	x := newHarness(t, "foo bar\nsecond\n")
	x.doN("select.charRight", 3)
	x.do("clipboard.copy")
	if x.host.clip != "foo" {
		t.Errorf("copied %q", x.host.clip)
	}
	x.do("cursor.lineEnd")
	x.do("clipboard.paste")
	x.wantText("foo barfoo\nsecond\n")
	x.doN("select.charLeft", 3)
	x.do("clipboard.cut")
	x.wantText("foo bar\nsecond\n")
	if x.host.clip != "foo" {
		t.Errorf("cut %q", x.host.clip)
	}

	// nothing selected: the whole line, pasted back as a line
	x.do("clipboard.cut")
	x.wantText("second\n")
	if x.host.clip != "foo bar\n" {
		t.Errorf("cut line %q", x.host.clip)
	}
	x.doN("cursor.charRight", 3)
	x.do("clipboard.paste")
	x.wantText("foo bar\nsecond\n")
	x.wantSel("11") // still between "sec" and "ond"
}

func TestPasteWithSeveralCursors(t *testing.T) {
	x := newHarness(t, "a\nb\nc\n")
	x.setSel(0, selection.Caret(1), selection.Caret(3), selection.Caret(5))
	x.host.clip = "1\r\n2\n3\n" // one line per cursor, whatever its line endings
	x.do("clipboard.paste")
	x.wantText("a1\nb2\nc3\n")
	x.wantSel("2* 5 8")
	x.host.clip = "X\nY"
	x.do("clipboard.paste") // two lines, three cursors: everything at each
	x.wantText("a1X\nY\nb2X\nY\nc3X\nY\n")

	// copy with several selections joins them with line breaks
	y := newHarness(t, "one two three")
	y.setSel(0, selection.Range{Anchor: 0, Head: 3}, selection.Range{Anchor: 8, Head: 13})
	y.do("clipboard.copy")
	if y.host.clip != "one\nthree" {
		t.Errorf("copied %q", y.host.clip)
	}
}

func TestIndentation(t *testing.T) {
	x := newHarness(t, "\tfoo")
	x.do("cursor.lineEnd")
	x.do("edit.newline")
	x.wantText("\tfoo\n\t")
	x.typ("x")
	x.do("cursor.lineUp")
	x.do("cursor.lineStart")
	x.do("cursor.lineStart")
	x.do("edit.newline") // at column 0 there is no indent to keep
	x.wantText("\n\tfoo\n\tx")

	y := newHarness(t, "a\nb\n\nc\n")
	y.setSel(0, selection.Range{Anchor: 0, Head: 6})
	y.do("edit.tab")
	y.wantText("\ta\n\tb\n\n\tc\n") // the empty line gets nothing
	y.wantSel("0>9")
	y.do("edit.outdent")
	y.wantText("a\nb\n\nc\n")
	y.wantSel("0>6")
	y.do("edit.outdent") // nothing left to remove
	y.wantText("a\nb\n\nc\n")
	y.setSel(0, selection.Range{Anchor: 0, Head: 2}) // ends at the start of line 1: only line 0
	y.do("edit.tab")
	y.wantText("\ta\nb\n\nc\n")
	y.do("edit.undo")
	y.wantText("a\nb\n\nc\n")
	y.setSel(0, selection.Caret(1))
	y.do("edit.tab") // a caret: a tab character
	y.wantText("a\t\nb\n\nc\n")

	// a file indented with spaces
	z := newHarnessDoc(t, func(o buffer.Options) *Document {
		d := NewDocument("if x:\n    y\n", o)
		d.Path = "x.py"
		return d
	})
	z.do("edit.tab")
	z.wantText("    if x:\n    y\n")
	z.typ("ab")
	z.do("edit.tab")
	z.wantText("    ab  if x:\n    y\n")
	z.do("cursor.lineDown")
	z.do("edit.outdent")
	z.wantText("    ab  if x:\ny\n")
}

// visibleY returns the baseline y at which a line with this text was drawn.
func visibleY(c *recCanvas, text string) (float32, bool) {
	for _, g := range c.glyphs {
		if g.text == text {
			return g.origin.Y, true
		}
	}
	return 0, false
}

func TestScrollAnchorIsAMarkerAndHoldsTheView(t *testing.T) {
	x := newHarness(t, numbered(500))
	x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 100*21 + 7}})
	x.frame()
	s := x.doc.Buf.Snapshot()
	if n := s.Markers().Len(); n != 1 || !x.ed.anchor.ok {
		t.Fatalf("%d markers in the buffer, anchor ok %v", n, x.ed.anchor.ok)
	}
	mk, ok := s.Marker(x.ed.anchor.id)
	if !ok || mk.Layer != ScrollLayer {
		t.Fatalf("anchor marker %+v, %v", mk, ok)
	}
	if want := s.Text().LineStart(100); mk.Start != want || mk.End != want {
		t.Errorf("anchor marker at %d..%d, want line 100's start %d", mk.Start, mk.End, want)
	}
	y0, ok := visibleY(x.frame(), "line 105")
	if !ok {
		t.Fatal("line 105 not drawn")
	}
	check := func(what string) {
		t.Helper()
		y, ok := visibleY(x.frame(), "line 105")
		if !ok || y != y0 {
			t.Errorf("%s: line 105 at y=%v (drawn %v), was %v", what, y, ok, y0)
		}
	}
	lineStart := func(l int) int { x.ed.sync(); return x.ed.text.LineStart(l) }

	x.ed.AgentReplace(lineStart(50), lineStart(50), "new\nnew\nnew\n")
	check("agent inserted three lines above")
	if x.ed.TopLine() != 103 {
		t.Errorf("top line %d, want 103", x.ed.TopLine())
	}
	x.ed.AgentReplace(lineStart(10), lineStart(30), "")
	check("agent deleted twenty lines above")
	x.ed.AgentReplace(lineStart(x.ed.TopLine()), lineStart(x.ed.TopLine()), "at the top edge\n")
	check("agent inserted at the first visible line's start")
	x.ed.AgentReplace(lineStart(400), lineStart(400), "below\n")
	check("agent inserted below")
	x.do("agent.undoTurn")
	x.do("agent.undoTurn")
	check("agent turns undone")

	// the human's own edit far above, then its undo: cmd-Z goes to where it
	// undid, so the view is allowed to move there; coming back must find
	// the same lines
	x.setSel(0, selection.Caret(lineStart(5)))
	x.typ("z")
	x.do("edit.undo")
	x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 1}}) // any scroll: back to where the view was anchored
	if strings.Contains(x.text(), "z") {
		t.Error("undo did not remove the edit")
	}
}

func TestHumanEditAboveViewportThroughSecondCursor(t *testing.T) {
	x := newHarness(t, numbered(500))
	x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 100 * 21}})
	x.frame()
	y0, _ := visibleY(x.frame(), "line 103")
	x.ed.sync()
	x.setSel(1, selection.Caret(x.ed.text.LineStart(5)), selection.Caret(x.ed.text.LineEnd(110)))
	x.do("edit.newline")
	if y, ok := visibleY(x.frame(), "line 103"); !ok || y != y0 {
		t.Errorf("line 103 at %v (drawn %v), was %v", y, ok, y0)
	}
}

func TestPixelModeShowsTheDifference(t *testing.T) {
	x := newHarness(t, numbered(500))
	x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 100 * 21}})
	y0, _ := visibleY(x.frame(), "line 105")
	x.do("view.toggleScrollAnchoring")
	x.do("agent.simulateEdit")
	if y, ok := visibleY(x.frame(), "line 105"); ok && y == y0 {
		t.Error("with anchoring off, an insert above should move the text")
	}
}

func TestStatusStrip(t *testing.T) {
	x := newHarness(t, "héllo\nworld\n")
	has := func(parts ...string) {
		t.Helper()
		s, _ := x.ed.StatusText()
		for _, p := range parts {
			if !strings.Contains(s, p) {
				t.Errorf("status %q lacks %q", s, p)
			}
		}
	}
	lacks := func(p string) {
		t.Helper()
		if s, _ := x.ed.StatusText(); strings.Contains(s, p) {
			t.Errorf("status %q has %q", s, p)
		}
	}
	has("Ln 1, Col 1")
	lacks("modified")
	lacks("last change")
	x.doN("select.charRight", 3)
	has("Ln 1, Col 4", "(3 selected)") // columns and sizes in characters, not bytes
	x.do("cursor.lineDown")
	x.typ("!")
	has("Ln 2, Col 5", "● modified", "last change: human")
	x.ed.AgentReplace(0, 0, "#")
	has("last change: agent")
	x.setSel(0, selection.Caret(0), selection.Caret(3))
	has("2 cursors")
	// the strip is painted
	found := false
	want, _ := x.ed.StatusText()
	for _, g := range x.frame().glyphs {
		found = found || g.text == want
	}
	if !found {
		t.Error("status text not drawn")
	}
}

func TestSelectionPaintOnlyVisibleLines(t *testing.T) {
	x := newHarness(t, numbered(5000))
	x.do("select.all")
	x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 2000 * 21}})
	c := x.frame()
	n := 0
	for _, f := range c.fills {
		if f.c == x.ed.Theme.Tints.Selection {
			n++
		}
	}
	if n == 0 || n > 2*21 {
		t.Errorf("%d selection rects for 20 visible lines of a 5000-line selection", n)
	}
	// Text glyphs are counted apart from the status strip's: the strip draws
	// its changing stats one call per digit (volatileGlyphs), a number that
	// says nothing about which lines were painted.
	// Every document line reads "line N"; nothing in the strip does.
	text, status := 0, 0
	for _, g := range c.glyphs {
		if strings.HasPrefix(g.text, "line ") {
			text++
		} else {
			status++
		}
	}
	if text > 3*22+2 {
		t.Errorf("%d text glyph calls (and %d in the status strip): off-screen lines painted?", text, status)
	}
}

func TestMultiCaretPaint(t *testing.T) {
	x := newHarness(t, "aaa\nbbb\nccc\n")
	x.setSel(0, selection.Caret(1), selection.Caret(5), selection.Caret(9))
	n := 0
	for _, f := range x.frame().fills {
		if f.c == x.ed.Theme.You && !x.inLane(f.r) {
			n++
		}
	}
	if n != 3 {
		t.Errorf("%d carets drawn, want 3", n)
	}
}

func TestIMEComposition(t *testing.T) {
	x := newHarness(t, "ab")
	x.do("cursor.charRight")
	x.ed.ReplaceText(1, 1, "n")
	x.ed.SetMarkedRange(1, 2)
	x.ed.ReplaceText(1, 2, "ni")
	x.ed.ReplaceText(1, 3, "你")
	x.ed.SetMarkedRange(0, 0)
	x.wantText("a你b")
	if _, _, ok := x.ed.MarkedRange(); ok {
		t.Error("still composing")
	}
	if a, b := x.ed.Selection(); a != 2 || b != 2 {
		t.Errorf("IME selection %d,%d (runes)", a, b)
	}
	if x.ed.Len() != 3 || x.ed.TextForRange(1, 2) != "你" {
		t.Errorf("Len %d, range %q", x.ed.Len(), x.ed.TextForRange(1, 2))
	}
	// An agent edit before the composition: the platform is not told of it
	// while it composes (design 18), so its picture keeps the marked range
	// where it was, and its next update lands on the marked text, which
	// moved with the agent's edit.
	x.ed.ReplaceText(2, 2, "x")
	x.ed.SetMarkedRange(2, 3)
	x.ed.AgentReplace(0, 0, "##")
	if s, e, ok := x.ed.MarkedRange(); !ok || s != 2 || e != 3 {
		t.Errorf("marked range %d..%d %v after an agent insert, want the platform's 2..3", s, e, ok)
	}
	x.ed.ReplaceText(2, 3, "y")
	x.ed.SetMarkedRange(0, 0)
	x.wantText("##a你yb")
}

func TestLongLineKeystrokeShapesOneSegment(t *testing.T) {
	var sb strings.Builder
	for i := 0; sb.Len() < 100_000; i++ {
		sb.WriteString("word ")
	}
	x := newHarness(t, sb.String())
	n := 0
	sh := countShaper{fakeShaper{W: 8}, &n}
	fr := func() {
		x.ed.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: testW, Y: testH}, Scale: 2}, &recCanvas{}, sh)
	}
	fr()
	x.do("cursor.lineEnd")
	fr()
	n = 0
	x.typ("x")
	fr()
	if n > 400 {
		t.Errorf("a keystroke at the end of a 100,000-character line shaped %d bytes", n)
	}
}
