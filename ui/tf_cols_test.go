package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Jumps reveal columns; the comment keys need the selected text itself
// painted (R84 by columns, branch tf-cols).

// longLineFile is a file whose first line is far wider than the pane:
// "beta" starts 40,006 bytes in.
func longLineFile() (string, int) {
	text := "start " + strings.Repeat("x ", 20000) + "beta end\nnext\n"
	return text, strings.Index(text, "beta")
}

// tfColsAtStart opens the long line with find's query "beta" remembered,
// the box closed and the view at the line's start, painted.
func tfColsAtStart(t *testing.T) (*Workspace, *surface, string, int) {
	t.Helper()
	text, at := longLineFile()
	w, s := newFind(t, map[string]string{"a.go": text})
	s.chord('f', 0)
	s.typ("beta")
	s.press(port.KeyEscape, 0)
	s.settle()
	w.cur.ed.SelectRange(s.h, 0, 0)
	s.settle()
	if !slicesHasPrefixTF(s.c.texts, "start x x") || slicesContainsTF(s.c.texts, "beta") {
		t.Fatalf("the view does not show the line's start only: %q", s.c.texts)
	}
	return w, s, text, at
}

// BIG. A jump (find next) selects "beta" 40,000 columns right of what the
// screen shows; cmd-K before any frame painted it must refuse (press
// again), not open a box quoting text never on screen.
func TestTFColsJumpFarRightThenKey(t *testing.T) {
	w, s, _, at := tfColsAtStart(t)
	s.chord('g', 0) // find next: a jump
	if a, b := s.sel(); a != at || b != at+4 {
		t.Fatalf("find next selected [%d, %d), want [%d, %d)", a, b, at, at+4)
	}
	w.Run(s.h, CmdComment)
	if c := w.comp; c != nil {
		t.Fatalf("BIG: cmd-K before a frame opened a box quoting %q, which the screen never showed", c.sel.Quote)
	}
	if w.Message() != noCommentSel { // R93's line: what to do, not "press again"
		t.Errorf("the refusal says %q, want %q", w.Message(), noCommentSel)
	}
}

// After one frame the view has scrolled sideways to the jump's match, and
// cmd-K acts on it.
func TestTFColsJumpFarRightFrameThenKey(t *testing.T) {
	w, s, _, _ := tfColsAtStart(t)
	s.chord('g', 0)
	s.frame()
	if !slicesContainsTF(s.c.texts, "beta") {
		t.Fatalf("the frame after the jump does not show the match: %q", s.c.texts)
	}
	w.Run(s.h, CmdComment)
	if c := w.comp; c == nil || c.sel.Quote != "beta" {
		t.Fatalf("after the frame painted it, cmd-K did not open on \"beta\": %v %q", c != nil, w.Message())
	}
}
func slicesHasPrefixTF(ss []string, p string) bool {
	for _, s := range ss {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func slicesContainsTF(ss []string, p string) bool {
	for _, s := range ss {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}

// BIG. A jump's selection that fits on the screen is shown whole, not only
// its caret end: with the view at the far right of a long line, a jump back
// left to a 30-byte name must bring the name's start into view too, or the
// comment key refuses it at every press (its start never painted).
func TestTFColsJumpLeftShowsWholeSelection(t *testing.T) {
	name := "the_name_thirty_bytes_long_abc"
	text := "start " + strings.Repeat("x ", 20000) + name + " " + strings.Repeat("y ", 3000) + "end\nnext\n"
	at := strings.Index(text, name)
	w, s := newFind(t, map[string]string{"a.go": text})
	end := strings.Index(text, "end\n") + 3
	w.cur.ed.SelectRange(s.h, end, end)
	s.settle()
	if !slicesContainsTF(s.c.texts, "y end") {
		t.Fatalf("the view is not at the line's end: %q", s.c.texts)
	}
	w.cur.ed.Jump(s.h, at, at+len(name))
	s.frame()
	w.Run(s.h, CmdComment)
	if c := w.comp; c == nil || c.sel.Quote != name {
		t.Fatalf("cmd-K after the frame showed the selection did not open on it: %q", w.Message())
	}
}

// BIG. A jump's selection wider than the view is never painted whole: the
// comment key refuses it, at every press, and says what to do (select it
// yourself; no "press again", which would loop, R60a).
func TestTFColsJumpWiderThanViewRefuses(t *testing.T) {
	for _, frames := range []int{0, 1, 3} {
		w, s, _, at := tfColsAtStart(t)
		w.cur.ed.Jump(s.h, at-2000, at+4)
		for range frames {
			s.frame()
		}
		w.Run(s.h, CmdComment)
		if c := w.comp; c != nil {
			t.Fatalf("BIG: after %d frames cmd-K opened a box on %d bytes the screen never showed whole", frames, len(c.sel.Quote))
		}
		if m := w.Message(); frames > 0 && (strings.Contains(m, "press again") || !strings.Contains(m, "select")) {
			t.Fatalf("after %d frames the refusal says %q; want what to do (select it yourself), not press again", frames, m)
		}
	}
}

// Attack (R60a): an agent inserting a line above every frame while the
// person jumps far right on a long line: one cmd-K after the jump's frame
// opens the box on the match.
func TestTFColsAttackAgentStreamThenKey(t *testing.T) {
	w, s, _, _ := tfColsAtStart(t)
	s.chord('g', 0)
	for range 10 {
		agentEdit(t, w.cur.doc.Buf)
		s.frame()
	}
	agentEdit(t, w.cur.doc.Buf) // and one more after the last frame
	w.Run(s.h, CmdComment)
	if c := w.comp; c == nil || c.sel.Quote != "beta" {
		t.Fatalf("under a stream above, cmd-K after the jump's frames did not open on \"beta\": %q", w.Message())
	}
}

// Attack: a multibuffer excerpt of a long line (wrapped, as the
// multibuffer is): find's jump far right into it, cmd-K before the frame
// refuses; after it, acts.
func TestTFColsAttackMultibufferLongLine(t *testing.T) {
	text, _ := longLineFile()
	for _, frame := range []bool{false, true} {
		w, s := newFind(t, map[string]string{"a.go": "a\n", "b.go": "one\n" + text})
		if err := w.OpenMultibuffer(s.h, []string{"b.go:2-2"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		s.chord('\\', port.ModAlt)
		s.chord('\\', port.ModAlt) // the results' side
		s.frame()
		s.chord('f', 0)
		s.typ("beta")
		s.press(port.KeyEnter, 0)
		s.press(port.KeyEscape, 0)
		if frame {
			s.frame()
		}
		_, ed := w.listResults().list.Focused()
		if r := ed.Selections().Main(); ed.Text()[r.From():r.To()] != "beta" {
			t.Fatalf("find did not select the match: %v", r)
		}
		w.Run(s.h, CmdComment)
		if c := w.comp; frame != (c != nil) {
			t.Fatalf("frame %v: box %v (%q)", frame, c != nil, w.Message())
		}
		if c := w.comp; c != nil && c.sel.Quote != "beta" {
			t.Fatalf("the box quotes %q", c.sel.Quote)
		}
	}
}

// Attack (R93): he selects a long added line in the review's code view
// with shift-arrows and goes to the item in its file (a jump): the file
// pane does not wrap and cannot show it whole, so cmd-K refuses with R93's
// line, though he made the selection.
func TestTFColsAttackOwnReviewSelectionToFile(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	if err := d.GoTo("// Point is"); err != nil {
		t.Fatal(err)
	}
	long := "// qq" + strings.Repeat("q", 400) + " end"
	d.Type(long + "\n")
	d.Chord('S', 0)
	s.until("the review of the saved edit", func() bool {
		return !l.W.Document().Modified() && !l.W.Busy() && len(l.W.ReviewItems()) == 1
	})
	for range 3 {
		s.frame()
	}
	w := l.W
	if err := w.CodeGoTo(s.h, "// qq"); err != nil {
		t.Fatal(err)
	}
	s.frame()
	for range len(long) {
		w.Event(s.h, port.KeyEvent{Key: port.KeyRight, Mods: port.ModShift})
	}
	s.frame()
	_, ed := w.rv.code.list.Focused()
	if r := ed.Selections().Main(); r.To()-r.From() != len(long) {
		t.Fatalf("premise: shift-arrows selected %d bytes", r.To()-r.From())
	}
	w.Run(s.h, CmdItemToFile)
	s.frame()
	if w.keysRole() != paneLeft {
		t.Fatalf("premise: not in the file: %q", w.Message())
	}
	if r := w.cur.ed.Selections().Main(); r.To()-r.From() != len(long) {
		t.Fatalf("premise: the file's selection is %d bytes", r.To()-r.From())
	}
	w.Run(s.h, CmdComment)
	if c := w.comp; c != nil || w.Message() != noCommentSel { // R93: not all on screen in the file, whoever made it
		t.Fatalf("his selection, wider than the file pane, carried there: box %v, %q", c != nil, w.Message())
	}
}
