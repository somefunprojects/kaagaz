package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// Jumps reveal columns (branch tf-cols): after a jump's frame, a selection
// that fits the view is inside the view's sides, both ends; one that does
// not has its caret end in view with the usual margin.

// inSides reports whether the content x of bytes from and to of the text
// are inside the sides the editor shows now.
func inSides(e *Editor, from, to int) bool {
	textW := float64(e.size.X - e.textLeft())
	_, _, x0 := e.caretPos(from)
	_, _, x1 := e.caretPos(to)
	return x0 >= e.scrollX && x1 <= e.scrollX+textW
}

func TestTFColsJumpShowsWholeSelection(t *testing.T) {
	name := "the_name_thirty_bytes_long_abc"
	text := "start " + strings.Repeat("x ", 20000) + name + " " + strings.Repeat("y ", 3000) + "end\nnext\n"
	at := strings.Index(text, name)
	end := strings.Index(text, "end\n") + 3
	for _, c := range []struct {
		name       string
		from       int // where the caret is first
		anchor, hd int
	}{
		{"from the far right, head right", end, at, at + len(name)},
		{"from the start, head right", 0, at, at + len(name)},
		{"a caret (go to line, outline) from the far right", end, at, at},
		{"a caret from the start", 0, at + len(name), at + len(name)},
	} {
		x := newHarness(t, text)
		e := x.ed
		e.SelectRange(x.host, c.from, c.from)
		x.frame()
		x.frame()
		e.Jump(x.host, c.anchor, c.hd)
		x.frame()
		if !inSides(e, min(c.anchor, c.hd), max(c.anchor, c.hd)) {
			t.Errorf("%s: the jump's selection fits the view but is not all in it (scrollX %v)", c.name, e.scrollX)
		}
	}
}

// agentEdit replaces [a, b) of x's document with s as another writer.
func agentEdit(t *testing.T, x *harness, a, b int, s string) {
	t.Helper()
	snap := x.doc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: a, End: b, Text: s})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	x.ed.TextView() // as the comment key's caller does: the text as the key finds it
}

// tfLong is a long line with name 40,000 columns in, and lines below.
func tfLong(name string) (string, int) {
	text := "start " + strings.Repeat("x ", 20000) + name + " " + strings.Repeat("y ", 3000) + "end\nnext\nlast\n"
	return text, strings.Index(text, name)
}

// Attack: a jump far right; before a frame the selection is not seen, after
// one it is; sideways back to the line's start, it still counts (painted
// whole once, R84: a host's selection counts once painted).
func TestTFColsAttackJumpBeforeAfterFrame(t *testing.T) {
	text, at := tfLong("beta")
	x := newHarness(t, text)
	e := x.ed
	x.frame()
	e.Jump(x.host, at, at+4)
	if e.SeenAsIs(at, at+4, true) {
		t.Fatal("seen before any frame painted it")
	}
	if !e.SelectionFits(at, at+4) {
		t.Fatal("four bytes do not fit")
	}
	x.frame()
	if !e.SeenAsIs(at, at+4, true) || e.HostSel() {
		t.Fatal("not seen after the frame that painted it")
	}
	e.Event(x.host, port.ScrollEvent{Delta: port.Point{X: -1e7}})
	x.frame()
	if e.scrollX != 0 || e.SeenAsIs(at, at+4, true) { // R93: the latest frame no longer shows it
		t.Fatalf("scrolled back (scrollX %v): still counts as seen", e.scrollX)
	}
}

// Attack: an agent's edits on other lines every frame do not keep a jump's
// selection unseen (R60a); one inside it refuses until a frame paints it.
func TestTFColsAttackAgentEdits(t *testing.T) {
	text, at := tfLong("beta")
	x := newHarness(t, text)
	e := x.ed
	x.frame()
	e.Jump(x.host, at, at+4)
	for i := range 5 {
		n := len(x.doc.Buf.Snapshot().Text().String())
		agentEdit(t, x, n, n, "more\n")
		x.frame()
		if !e.SeenAsIs(at, at+4, true) {
			t.Fatalf("frame %d: the agent's edits below keep the jump's selection unseen", i)
		}
	}
	// a new jump, and the agent changes text inside it before the frame
	e.Jump(x.host, at-4, at+4)
	agentEdit(t, x, at+1, at+2, "E")
	a, b := e.Selection()
	if e.SeenAsIs(min(a, b), max(a, b), true) {
		t.Fatal("an agent's edit inside an unpainted jump's selection counted as seen")
	}
	x.frame()
	if !e.SeenAsIs(min(a, b), max(a, b), true) {
		t.Fatal("not seen after the frame that painted the edited text")
	}
	agentEdit(t, x, at+1, at+2, "F") // after it was painted: someone else's edit inside it
	if e.SeenAsIs(min(a, b), max(a, b), true) {
		t.Fatal("someone else's edit inside a seen selection did not refuse (R84)")
	}
}

// Attack (R93): his own drag selection, once he scrolls sideways away from
// part of it, is not all on screen: refused, as anyone's.
func TestTFColsAttackOwnDragThenScrollAway(t *testing.T) {
	text := strings.Repeat("abcdefghij", 300) + "\nnext\n"
	x := newHarness(t, text)
	e := x.ed
	x.press(0, 2, 1, 0)
	x.dragTo(0, 60)
	x.release()
	x.frame()
	a, b := e.Selection()
	if b-a < 50 {
		t.Fatalf("the drag selected [%d, %d)", a, b)
	}
	e.Event(x.host, port.ScrollEvent{Delta: port.Point{X: 2000}})
	x.frame()
	if e.scrollX == 0 {
		t.Fatal("did not scroll sideways")
	}
	if e.SeenAsIs(min(a, b), max(a, b), true) {
		t.Fatal("a selection partly scrolled off counts as seen")
	}
}

// Attack: a selection wider than the view: its start is at the left
// margin (the one wide-range rule of a jump, keys-replace 753cfe36), its
// caret end off the side; it never counts as seen for the comment keys
// (every column of it painted) and it does not fit (they say to select it
// yourself); for replace (SeenRange) it counts, from its start as much as
// fits.
func TestTFColsAttackWiderThanView(t *testing.T) {
	text, at := tfLong("beta")
	x := newHarness(t, text)
	e := x.ed
	x.frame()
	e.Jump(x.host, at-2000, at+4)
	for range 3 {
		x.frame()
	}
	textW := float64(e.size.X - e.textLeft())
	_, _, hx := e.caretPos(at + 4)
	_, _, ax := e.caretPos(at - 2000)
	if m := float64(min(4*e.charW, float32(textW)/4)); ax-e.scrollX != m {
		t.Errorf("the start is not at the left margin: x %v, scrollX %v, margin %v", ax, e.scrollX, m)
	}
	if hx <= e.scrollX+textW {
		t.Errorf("the caret end is in view?")
	}
	e.TextView()
	if e.SeenAsIs(at-2000, at+4, true) || e.SelectionFits(at-2000, at+4) {
		t.Error("a selection wider than the view counted as seen or as fitting")
	}
	if !e.SeenRange(at-2000, at+4) {
		t.Error("SeenRange (replace's meaning) does not count a wide range shown from its start")
	}
}

// Attack: wide runes, combining marks and tabs at the edge: a jump to them
// shows them whole after a frame, and one that straddles the side before
// it is not seen.
func TestTFColsAttackRunesAndTabsAtTheEdge(t *testing.T) {
	for _, name := range []string{"漢字かな漢字", "éééx", "\t\tbeta\t", "😀👍🏽x"} {
		text, at := tfLong(name)
		x := newHarness(t, text)
		e := x.ed
		x.frame()
		e.Jump(x.host, at, at+len(name))
		x.frame()
		if !e.SeenAsIs(at, at+len(name), true) {
			t.Errorf("%q: not seen after the jump's frame", name)
		}
		// now put the side through the middle of it
		_, _, x0 := e.caretPos(at)
		textW := float64(e.size.X - e.textLeft())
		e.SelectRange(x.host, 0, 0)
		x.frame()
		e.Event(x.host, port.ScrollEvent{Delta: port.Point{X: float32(x0 + 12 - textW)}})
		x.frame()
		e.Jump(x.host, at, at+len(name)) // and no frame: what was painted cut it
		if e.SeenAsIs(at, at+len(name), true) {
			t.Errorf("%q: cut by the side (scrollX %v, x0 %v), counted as seen", name, e.scrollX, x0)
		}
	}
}

// Attack: two editors on one document (two sides): each one's own frame
// decides; a jump in one, painted there, says nothing of the other.
func TestTFColsAttackTwoSides(t *testing.T) {
	text, at := tfLong("beta")
	x := newHarness(t, text)
	other := NewEditor(x.doc, port.FontSpec{Family: "Mono", Size: 14})
	paint := func(e *Editor) {
		e.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: testW, Y: testH}, Scale: 2}, &recCanvas{}, fakeShaper{W: testCW})
	}
	paint(other)
	x.frame()
	other.Jump(x.host, at, at+4)
	x.ed.Jump(x.host, at, at+4)
	paint(other)
	if !other.SeenAsIs(at, at+4, true) {
		t.Error("the side that painted the jump does not count it")
	}
	if x.ed.SeenAsIs(at, at+4, true) {
		t.Error("the side that did not paint it counts it")
	}
	x.frame()
	if !x.ed.SeenAsIs(at, at+4, true) {
		t.Error("after its own frame, not seen")
	}
}

// Attack: wrapped, no regression: a jump into a long wrapped line counts
// after its frame; a tab hanging past the edge at a soft break.
func TestTFColsAttackWrapped(t *testing.T) {
	text, at := tfLong("beta")
	x := newHarness(t, text)
	e := x.ed
	e.Wrap = true
	x.frame()
	e.Jump(x.host, at, at+4)
	x.frame()
	if !e.SeenAsIs(at, at+4, true) {
		t.Error("wrapped: a jump's selection not seen after its frame")
	}
	cols := int(float64(e.size.X-e.textLeft()) / testCW)
	for pad := cols - 6; pad <= cols+1; pad++ {
		line := strings.Repeat("a", pad) + "\t\tbeta tail\n"
		x := newHarness(t, "top\n"+line+"next\n")
		e := x.ed
		e.Wrap = true
		x.frame()
		from := 4 + pad
		e.Jump(x.host, from, from+6)
		x.frame()
		x.frame()
		if !e.SeenAsIs(from, from+6, true) && e.SelectionFits(from, from+6) {
			t.Errorf("pad %d: tabs at the soft break: never seen, yet said to fit (press again would loop)", pad)
		}
	}
}

// Attack: an excerpt of a multibuffer with a long line. Wrapped (as the
// multibuffer and the review's code view are), a jump far right into it
// counts after the List's frame. Not wrapped: the List's frame must reveal
// it sideways, or the key refuses it at every press.
func TestTFColsAttackExcerptLongLine(t *testing.T) {
	for _, wrap := range []bool{true, false} {
		text, at := tfLong("beta")
		doc := NewDocument("top\n"+text, buffer.Options{})
		at += 4
		it, _ := excerptOf(t, 11, doc, 0, doc.Buf.Snapshot().Text().LineStart(3))
		src := &listSrc{snap: &listSnap{items: []Item{it}}}
		l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
		l.Wrap = wrap
		x := &listHarness{t: t, l: l, src: src, h: &nopHost{}, now: time.Unix(1000, 0), W: 600, H: 400}
		t.Cleanup(l.Close)
		l.Event(x.h, port.FocusEvent{Focused: true})
		x.frame()
		l.FocusItem(x.h, 11)
		ed := l.EditorOf(11)
		ed.Jump(x.h, at, at+4)
		ed.TextView()
		if ed.SeenAsIs(at, at+4, true) {
			t.Errorf("wrap %v: seen before the frame", wrap)
		}
		x.frame()
		ed.TextView()
		if !ed.SeenAsIs(at, at+4, true) {
			t.Errorf("wrap %v: a jump far right in an excerpt is not seen after the List's frame (scrollX %v)", wrap, ed.scrollX)
		}
	}
}

// Attacks (R93): a wide jump selection (never painted whole) is never seen
// through shift-extend both ways, undo and redo of typing over it, and
// toggling a line comment on it; a select-all of a tall file is not either.
func TestTFColsAttackNotHisSurvives(t *testing.T) {
	text, at := tfLong("beta")
	x := newHarness(t, "// x\n"+text)
	at += 5
	e := x.ed
	x.frame()
	w := 3 * viewCols(e)
	seen := func() bool { a, b := e.Selection(); e.TextView(); return e.SeenAsIs(min(a, b), max(a, b), true) }
	e.Jump(x.host, at, at+w)
	x.frame()
	for _, step := range []struct {
		name string
		do   func()
	}{
		{"shift-right", func() { x.key(port.KeyRight, port.ModShift) }},
		{"shift-left", func() { x.key(port.KeyLeft, port.ModShift) }},
		{"shift-left again", func() { x.key(port.KeyLeft, port.ModShift) }},
		{"typed over, undone", func() { x.pause(5 * time.Second); x.typ("z"); x.frame(); x.pause(5 * time.Second); x.do("edit.undo") }},
		{"redone, undone", func() { x.do("edit.redo"); x.frame(); x.do("edit.undo") }},
		{"toggle comment", func() { x.do("edit.toggleComment") }},
	} {
		step.do()
		x.frame()
		if a, b := e.Selection(); a != b && seen() {
			t.Errorf("%s: the jump's wide selection counts as seen", step.name)
		}
	}
	e.Jump(x.host, at, at+8)
	x.key(port.KeyRight, port.ModShift) // before any frame: still the jump's
	if seen() {
		t.Error("extended before a frame: counts")
	}
	x.frame()
	a, b := e.Selection()
	if seen() != e.allSeen(min(a, b), max(a, b)) || seen() == e.HostSel() {
		t.Errorf("seen %v disagrees with what the frame showed (HostSel %v, scrollX %v)", seen(), e.HostSel(), e.scrollX)
	}
	x.cmd('a', 0)
	x.frame()
	if seen() {
		t.Error("select-all of a file taller than the view counts as seen (R93)")
	}
}
