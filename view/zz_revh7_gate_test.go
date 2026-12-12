package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// rev-h7-ime: a reviewer's attacks on the window gate (imegate.go), with
// h7Gio as the platform. Each test names the promise it holds the change
// to (the brief's 1-4).

// Promise 3, R7: an agent edit touching the main cursor's marked text,
// with three cursors, cancels the composition: nothing of it lands at any
// cursor, the agent's text stays, one line says so, and the platform's
// late update and commit land nowhere.
func TestRevH7AgentHitCancelsAtEveryCursor(t *testing.T) {
	for main := 0; main < 3; main++ {
		x := newHarness(t, "aa\nbb\ncc\n")
		x.setSel(main, selection.Caret(2), selection.Caret(5), selection.Caret(8))
		g := h7Ed(t, x)
		g.marked("k")
		g.marked("かな")
		g.frame()
		ms := x.ed.markS
		z2Agent(t, x, ms, ms+len("か"), "Z") // the agent rewrites か
		x.ed.sync()
		if x.ed.msg == "" {
			t.Errorf("main=%d: cancelled with no line", main)
		}
		g.marked("かなn")
		g.commit("仮名")
		g.frame()
		want := []string{"aa", "bb", "cc"}
		want[main] += "Z"
		if got := x.text(); got != strings.Join(want, "\n")+"\n" {
			t.Errorf("main=%d: text %q, want %q", main, got, strings.Join(want, "\n")+"\n")
		}
	}
}

// The builder's doubt: an agent's edit inside a suspended cursor's text
// does not cancel. The person's text is safe, but the agent's text inside
// the suspended text is taken by the commit (or the cancel): the main
// cursor's composition keeps an agent's text (markLeft), a suspended one
// does not.
func TestRevH7AgentTextInsideSuspendedSlotKept(t *testing.T) {
	for _, end := range []string{"commit", "cancel"} {
		x := newHarness(t, "aa\nbb\n")
		x.setSel(0, selection.Caret(2), selection.Caret(5))
		g := h7Ed(t, x)
		g.marked("ka") // one keystroke of two runes: "aaka\nbbka\n", suspended "ka" at 7..9
		if x.text() != "aaka\nbbka\n" || !x.ed.Composing() {
			t.Fatalf("setup: %q composing=%v", x.text(), x.ed.Composing())
		}
		z2Agent(t, x, 8, 8, "Z") // between k and a at the second cursor
		x.ed.sync()
		// retired: "the composition goes on" (the manager's ruling of 2026-11-24, design 18: it cancels)
		if end == "commit" {
			g.commit("仮")
		} else {
			g.cancel()
		}
		g.frame()
		if got := x.text(); !strings.Contains(got, "Z") {
			t.Errorf("%s: the agent's Z is gone: %q", end, got)
		}
		if got := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(x.text(), "仮", ""), "Z", ""), "ka", ""); got != "aa\nbb\n" {
			t.Errorf("%s: the person's text is now %q", end, got)
		}
	}
}

// Promise 2 and Escape (the person's move: as typed). Escape ends the
// composition as typed; the report at the next frame equals the
// platform's own picture, so Gio does not discard, and the input method,
// which never saw Escape, re-sends its marked text (an arrow in the
// candidate list) and then commits. The composition is no longer the
// editor's: the commit should land nowhere. Today the re-sent mark opens a
// new composition by offset over the as-typed text, and the commit
// replaces it. (With several cursors the report differs from Gio's
// picture, Gio discards, and this does not arise.)
func TestRevH7EscapeThenRemarkThenCommit(t *testing.T) {
	x := newHarness(t, "aa\nbb\n")
	x.setSel(0, selection.Caret(2))
	g := h7Ed(t, x)
	g.marked("k")
	g.marked("かな")
	g.frame()
	x.ed.Event(x.host, port.Stroke{Key: port.KeyEscape})
	if x.ed.Composing() {
		t.Fatal("Escape left the composition open")
	}
	asTyped := x.text()
	g.frame()
	if g.discards != 0 {
		t.Fatal("premise: Gio discarded")
	}
	g.marked("かな") // the input method's own picture: the same text
	g.commit("仮名")
	g.frame()
	if got := x.text(); got != asTyped {
		t.Errorf("after Escape the input method's commit landed: %q, want %q (as typed)", got, asTyped)
	}
}

// The same with a press at the main caret (the person's move; one cursor
// after it). The report equals Gio's picture, Gio keeps composing, and the
// commit should land nowhere.
func TestRevH7PressAtCaretThenRemarkThenCommit(t *testing.T) {
	x := newHarness(t, "aaaa\nbb\n")
	x.setSel(0, selection.Caret(2))
	g := h7Ed(t, x)
	g.marked("k")
	g.marked("か")
	g.frame()
	// press exactly where the main caret is: after か
	x.ed.sync()
	at := x.ed.sel.Main().Head
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: x.at(0, float32(x.ed.text.OffsetToRune(at))), Clicks: 1})
	x.release()
	if x.ed.Composing() {
		t.Fatal("a press left the composition open")
	}
	asTyped := x.text()
	g.frame()
	g.marked("か")
	g.commit("課")
	g.frame()
	if got := x.text(); got != asTyped {
		t.Errorf("after a press the input method's commit landed: %q, want %q (as typed)", got, asTyped)
	}
}

// Two editors over one Document behind one gate (the workspace's shape:
// the file on one side, the same file on the other). The keys move from A
// to B while A composes; B's caret is where A's is. The input method's
// late update re-sends its text, then commits. It is A's composition: it
// lands in neither editor; A's marked text stays as typed.
func TestRevH7SameFileOtherSideSameCaret(t *testing.T) {
	x := newHarness(t, "AAAA\nBBBB\n")
	x.setSel(0, selection.Caret(2))
	b := NewEditor(x.doc, port.FontSpec{Family: "Mono", Size: 14})
	cur := x.ed
	gate := NewIMEGate(func() (*Editor, *List) { return cur, nil })
	g := h7New(t, func() port.TextInputClient { return gate }, func() string { return cur.Text() })
	g.marked("k")
	g.marked("かな")
	g.frame()
	// the keys go to B (syncFocus: A loses focus, B gains it), and B's caret
	// is where A's is
	x.ed.Event(x.host, port.FocusEvent{Focused: false})
	b.Event(x.host, port.FocusEvent{Focused: true})
	b.sync()
	b.setSel(0, selection.Caret(2+len("かな")))
	cur = b
	asTyped := x.text()
	g.frame()
	g.marked("かな")
	g.commit("仮名")
	g.frame()
	if got := x.text(); got != asTyped {
		t.Errorf("A's composition was committed through B: %q, want %q", got, asTyped)
	}
}

// A paste during a composition (the person's command: as typed), then the
// platform's late commit: it lands nowhere, the paste is where the caret
// was, and nothing is duplicated.
func TestRevH7PasteThenLateCommit(t *testing.T) {
	for _, n := range []int{1, 2} {
		x := newHarness(t, "aa\nbb\n")
		x.setSel(0, []selection.Range{selection.Caret(2), selection.Caret(5)}[:n]...)
		g := h7Ed(t, x)
		g.marked("k")
		g.marked("か")
		x.ed.Event(x.host, port.PasteEvent{Text: "P"})
		g.commit("課")
		g.frame()
		got := x.text()
		if strings.Contains(got, "課") {
			t.Errorf("n=%d: the late commit landed after a paste: %q", n, got)
		}
		if strings.Count(got, "P") != n {
			t.Errorf("n=%d: %d pastes, want %d: %q", n, strings.Count(got, "P"), n, got)
		}
	}
}

// Redo during a composition (undo first, then compose, then redo): redo is
// a command, the composition stays as typed or redo is refused; the late
// commit lands nowhere and the person's text is intact.
func TestRevH7RedoDuringComposition(t *testing.T) {
	x := newHarness(t, "aaaa\n")
	x.setSel(0, selection.Caret(4))
	x.typ("X")
	x.pause(5e9)
	x.do("edit.undo")
	x.wantText("aaaa\n")
	x.setSel(0, selection.Caret(2))
	g := h7Ed(t, x)
	g.marked("k")
	g.marked("か")
	x.ed.Exec(x.host, "edit.redo", Args{})
	g.commit("課")
	g.frame()
	got := x.text()
	if strings.Contains(got, "課") {
		t.Errorf("the late commit landed after redo: %q", got)
	}
	if h7Person(strings.ReplaceAll(got, "X", "")) != "aaaa\n" {
		t.Errorf("the person's text changed: %q", got)
	}
}

// IME calls with no frame (a hidden window): two compositions and an
// agent's edit between them, no report at all. The second lands at the
// caret the agent's edit moved, the first stays where it began.
func TestRevH7BurstWithoutFrames(t *testing.T) {
	x := newHarness(t, "AAAA\nBBBB\n")
	x.setSel(0, selection.Caret(7))
	g := h7Ed(t, x)
	g.marked("k")
	g.marked("か")
	g.commit("課")
	z2Agent(t, x, 0, 0, "ZZ\n")
	g.marked("k")
	g.marked("き")
	g.commit("木")
	z2Agent(t, x, 0, 0, "Y")
	g.marked("s")
	g.cancel()
	g.commit("q") // a plain key
	g.frame()
	x.wantText("YZZ\nAAAA\nBB課木qBB\n")
}

// A refused commit while edits are allowed (the length limit) with several
// cursors: cancelled (R87), nothing of it at any cursor, one line.
func TestRevH7RefusedCommitSeveralCursors(t *testing.T) {
	x := newHarness(t, "aa\nbb\n")
	x.setSel(0, selection.Caret(2), selection.Caret(5))
	x.ed.MaxLen = len("aa\nbb\n") + 2*len("か") + 2 // room for か twice, not 仮名仮名
	g := h7Ed(t, x)
	g.marked("k")
	g.marked("か")
	g.commit("仮名仮名仮名")
	x.ed.sync()
	if x.ed.msg == "" {
		t.Errorf("refused commit with no line")
	}
	g.frame()
	x.wantText("aa\nbb\n")
}

// The review pane's List makes its editors again when the scale changes (the
// window moves to another display). With a composition open at two cursors
// in an excerpt: the person's text at the suspended cursor survives the
// next plain key, and the composition either goes on or ends with a line.
func TestRevH7ListScaleChangeDuringComposition(t *testing.T) {
	a := NewDocument(lines(40, "alpha"), buffer.Options{})
	ia, _ := excerptOf(t, 11, a, offOfLine(a, 5), offOfLine(a, 8))
	x := newListHarness(t, headItem(10, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}), ia)
	x.l.FocusItem(x.h, 11)
	_, ea := x.l.Focused()
	ea.sync()
	l5, l6 := offOfLine(a, 5), offOfLine(a, 6)
	ea.setSel(0, selection.Caret(l5+2), selection.Caret(l6+2))
	x.frame()
	g := h7New(t, x.l.TextInput, func() string {
		if _, ed := x.l.Focused(); ed != nil {
			return ed.Text()
		}
		return ""
	})
	g.marked("k")
	g.marked("かな")
	g.frame()
	// the scale changes
	c := &recCanvas{}
	x.l.Frame(x.h, port.FrameInfo{Now: x.now, Size: port.Point{X: x.W, Y: x.H}, Scale: 2}, c, fakeShaper{W: 8})
	_, eb := x.l.Focused()
	eb.sync()
	g.marked("かなに")
	g.commit("仮名に")
	g.frame()
	g.commit("x") // the person's next plain key
	g.frame()
	got := a.Buf.Snapshot().Text().String()
	line6 := strings.Split(got, "\n")[5]
	if !strings.HasPrefix(line6, "al") || !strings.Contains(line6, "pha 6") {
		t.Errorf("line 6 lost the person's text: %q", line6)
	}
	if !strings.Contains(line6, "k") && !strings.Contains(line6, "仮名に") {
		t.Errorf("line 6 %q: what the person typed at the second cursor is gone (the next key replaced it)", line6)
	}
}

// Dead keys at three cursors, Escape (as typed), the frame that tells the
// platform (Gio discards), a click elsewhere, and the person's next key:
// the accent stays at all three, the key lands only at the click.
func TestRevH7DeadKeysEscapeThenClick(t *testing.T) {
	x := newHarness(t, "aa\nbb\ncc\ndddd\n")
	x.setSel(1, selection.Caret(2), selection.Caret(5), selection.Caret(8))
	g := h7Ed(t, x)
	g.marked("´")
	g.frame()
	x.ed.Event(x.host, port.Stroke{Key: port.KeyEscape})
	g.frame()
	x.click(3, 2, 1, 0)
	g.frame()
	g.commit("e")
	g.frame()
	x.wantText("aa´\nbb´\ncc´\nddedd\n")
}

// Undo during a composition at two cursors (a command: as typed, then the
// undo), then the platform's late commit: the undo takes the keystroke
// back at both, and the commit lands nowhere.
func TestRevH7UndoSeveralCursorsThenLateCommit(t *testing.T) {
	x := newHarness(t, "aa\nbb\n")
	x.setSel(0, selection.Caret(2), selection.Caret(5))
	g := h7Ed(t, x)
	g.marked("k")
	g.marked("か")
	g.frame()
	x.do("edit.undo")
	g.commit("課")
	g.frame()
	x.wantText("aa\nbb\n")
	x.do("edit.redo")
	g.frame()
	if got := x.text(); strings.Contains(got, "課") || strings.Count(got, "か")+strings.Count(got, "k") > 2 {
		t.Errorf("after redo: %q", got)
	}
}

// An agent deletes the whole line under a composition at two cursors whose
// main one had replaced a selection: cancelled (a line), and what the main
// cursor's keystroke replaced is not put back inside the agent's edit.
func TestRevH7AgentDeletesLineUnderCompositionSelectionReplaced(t *testing.T) {
	x := newHarness(t, "aXXa\nbb\ncc\n")
	x.setSel(0, selection.Range{Anchor: 1, Head: 3}, selection.Caret(7))
	g := h7Ed(t, x)
	g.marked("k")
	g.marked("か")
	if !x.ed.Composing() {
		t.Fatal("premise")
	}
	line := x.ed.text.LineStart(1)
	z2Agent(t, x, 0, line, "") // the agent deletes the first line
	x.ed.sync()
	if x.ed.msg == "" {
		t.Errorf("cancelled with no line")
	}
	g.commit("課")
	g.frame()
	if got := x.text(); got != "bb\ncc\n" {
		t.Errorf("text %q, want the agent's deletion kept and nothing of the composition: %q", got, "bb\ncc\n")
	}
}

// The builder's doubt, at its edge: an agent deletes the whole line of a
// suspended cursor (whose keystroke had replaced the person's selection
// "XX"), and the composition goes on. Its commit, or its cancel, then puts
// text where that cursor's line was: glued to the next line.
func TestRevH7AgentDeletesSuspendedCursorsLine(t *testing.T) {
	for _, end := range []string{"commit", "cancel"} {
		x := newHarness(t, "aa\nbXXb\ncc\n")
		x.setSel(0, selection.Caret(2), selection.Range{Anchor: 4, Head: 6})
		g := h7Ed(t, x)
		g.marked("k")
		g.marked("か")
		if !x.ed.Composing() {
			t.Fatal("premise")
		}
		l1, l2 := x.ed.text.LineStart(1), x.ed.text.LineStart(2)
		z2Agent(t, x, l1, l2, "") // the agent deletes the suspended cursor's line
		x.ed.sync()
		if end == "commit" {
			g.commit("課")
		} else {
			g.cancel()
		}
		g.frame()
		got := x.text()
		if strings.Contains(got, "課cc") || strings.Contains(got, "XXcc") {
			t.Errorf("%s: text %q: text lands on the next line where the agent deleted the cursor's line", end, got)
		}
	}
}
