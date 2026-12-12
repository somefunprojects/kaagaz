package view

// Review 2: neighbours of the cases the first fix round closed. Each failing
// test states one defect; the comment says what is expected and what happens.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/selection"
)

func z2Agent(t *testing.T, x *harness, from, to int, text string) {
	t.Helper()
	b := x.doc.Buf
	s := b.Snapshot()
	cs, err := change.New(s.Text().Len(), change.Replace{Start: from, End: to, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := b.Apply(buffer.Tx{Actor: Agent, Base: s.Rev(), Changes: cs}); err != nil || len(res.Conflicts) > 0 {
		t.Fatalf("agent edit refused: %v %v", err, res.Conflicts)
	}
}

// A composition with several cursors. Only the main cursor's composing text
// is a tracked position (positions.markS/markE). What the input method's
// next update replaces at every OTHER cursor is "as many bytes before the
// caret as the main cursor has marked text before its caret" (ime.go,
// ReplaceText: pre/post). That is an offset relation kept outside the
// positions struct: nothing checks that those bytes are still the composing
// text. If another writer touches the composing text at a secondary cursor,
// the next update replaces whatever now stands before that caret.
//
// Expected: the document's own text ("aa", "bb", "cc") and the agent's text
// survive a composition, whatever the agent did to the letters being
// composed. Actual: see the failures.
func TestZZReview2IMESecondaryCursorsAndAnotherWriter(t *testing.T) {
	type act struct {
		name     string
		from, to int // relative to the composing letter k of the cursor attacked
		text     string
	}
	acts := []act{
		{"insert before k", 0, 0, "AGENT"},
		{"insert after k", 1, 1, "AGENT"},
		{"replace k", 0, 1, "AGENT"},
		{"delete k", 0, 1, ""},
		{"delete k and the letter before", -1, 1, ""},
		{"insert inside? (before k, one letter in)", -1, -1, "AGENT"},
	}
	kAt := []int{2, 6, 10} // "aak\nbbk\ncck\n"
	// asks: the platform reads the marked range (or, when the editor says
	// there is none, the selection) again after the agent's edit, as the
	// backend does each frame. Otherwise it acts on what it knew before.
	for _, asks := range []bool{false, true} {
		for main := 0; main < 3; main++ {
			for victim := 0; victim < 3; victim++ {
				if victim == main {
					continue // the main cursor's own marked text is tracked; this is about the others
				}
				for _, a := range acts {
					name := fmt.Sprintf("asks=%v main=%d victim=%d %s", asks, main, victim, a.name)
					func() {
						x := newHarness(t, "aa\nbb\ncc\n")
						defer func() {
							if p := recover(); p != nil {
								t.Errorf("%s: panic: %v (text %q)", name, p, x.text())
							}
						}()
						x.setSel(main, selection.Caret(2), selection.Caret(5), selection.Caret(8))
						s, _ := x.ed.Selection()
						x.ed.ReplaceText(s, s, "k")
						if x.text() != "aak\nbbk\ncck\n" {
							t.Fatalf("setup: %q", x.text())
						}
						_, h := x.ed.Selection()
						x.ed.SetMarkedRange(h-1, h)
						ms, me, _ := x.ed.MarkedRange() // the platform's view, before the agent
						z2Agent(t, x, kAt[victim]+a.from, kAt[victim]+a.to, a.text)
						for _, cur := range []string{"か", "漢字"} {
							if asks {
								var ok bool
								if ms, me, ok = x.ed.MarkedRange(); !ok {
									break // retired by the manager's ruling of 2026-11-24 (design 18): a touch of a suspended cursor's text cancels
								}
							}
							x.ed.ReplaceText(ms, me, cur)
							if !asks {
								asks2, _, _ := x.ed.MarkedRange()
								_ = asks2
								ms, me, _ = x.ed.MarkedRange()
							}
						}
						x.ed.SetMarkedRange(0, 0)
						got := x.text()
						want := []string{"aa", "bb", "cc"}
						if a.from < 0 && a.text == "" { // the agent itself deleted one letter
							want[victim] = want[victim][:1]
						}
						if a.from < 0 && a.text != "" {
							want[victim] = want[victim][:1] + "AGENT" + want[victim][1:]
						}
						for _, w := range want {
							if !strings.Contains(got, w) {
								t.Errorf("%s: the composition destroyed document text %q: %q", name, w, got)
							}
						}
						if a.text != "" && !strings.Contains(got, a.text) {
							t.Errorf("%s: the composition destroyed the agent's text: %q", name, got)
						}
					}()
				}
			}
		}
	}
}

// The same relation after the editor's own non-IME edit ends the composition
// (a paste event is not a key, so it is not held back). The platform does
// not know the composition ended and sends its next update for the marked
// range it has. Expected: every cursor survives, or the composition update
// is applied at all of them. Actual: the update takes the single-range path
// and the selection collapses to one caret; the other cursors are gone
// without a word.
func TestZZReview2IMEUpdateAfterOwnPasteKeepsCursors(t *testing.T) {
	x := newHarness(t, "aa\nbb\ncc\n")
	x.setSel(2, selection.Caret(2), selection.Caret(5), selection.Caret(8))
	s, _ := x.ed.Selection()
	x.ed.ReplaceText(s, s, "k")
	_, h := x.ed.Selection()
	x.ed.SetMarkedRange(h-1, h)
	ms, me, _ := x.ed.MarkedRange()
	x.ed.Event(x.host, port.PasteEvent{Text: "P"})
	x.wantText("aakP\nbbkP\ncckP\n")
	x.ed.ReplaceText(ms, me, "か") // stamped with the text before the paste
	if n := len(x.ed.Selections().Ranges()); n != 3 {
		t.Errorf("after a paste during a composition the input method's next update leaves %d cursor(s), want 3 (text %q, sel %s)", n, x.text(), x.sel())
	}
}

// dragState.idx is the index, in the selection set, of the range a drag is
// extending. It is a place in the text held outside positions: advance maps
// positions.drag but nothing renumbers idx when another writer's edit merges
// two ranges. Expected: the drag keeps extending the range it began with
// and the other cursors stay. Actual: it overwrites a different cursor.
func TestZZReview2DragIndexAfterForeignMerge(t *testing.T) {
	x := newHarness(t, numbered(12))
	l := func(i int) int { x.ed.sync(); return x.ed.text.LineStart(i) }
	x.click(1, 0, 1, 0)           // caret on line 1
	x.click(9, 0, 1, port.ModAlt) // caret on line 9
	x.press(3, 0, 1, port.ModAlt) // the gesture: a third caret on line 3, index 1 of 3
	if x.ed.gesture.idx != 1 || len(x.ed.Selections().Ranges()) != 3 {
		t.Fatalf("setup: idx %d sel %s", x.ed.gesture.idx, x.sel())
	}
	// the agent deletes lines 1..2 and the start of 3: the carets of lines 1
	// and 3 are now one
	z2Agent(t, x, l(1), l(3), "")
	x.frame()
	x.ed.sync()
	nine := x.ed.text.LineStart(7) // "line 9" is line 7 now
	before := x.sel()
	x.dragTo(1, 3) // drag three cells along the line the gesture began on
	x.release()
	rs := x.ed.Selections().Ranges()
	found := false
	for _, r := range rs {
		found = found || (r.Empty() && r.Head == nine)
	}
	if !found {
		t.Errorf("a drag after another writer merged two cursors rewrote the wrong range: the caret on \"line 9\" (offset %d) is gone; before %s, after %s", nine, before, x.sel())
	}
}

// z2CountSource fires hook on the n-th Snapshot call.
type z2CountSource struct {
	buf  *buffer.Buffer
	n    int
	at   int
	hook func()
}

func (s *z2CountSource) Snapshot() SourceSnapshot {
	snap := singleSnap{s.buf.Snapshot()}
	if s.n++; s.n == s.at && s.hook != nil {
		s.hook()
	}
	return snap
}

// Frame says: "From here on the frame works on one snapshot and does not
// look at the buffer again". paintStatus calls StatusText, which calls
// sync. A writer that commits while the text is being painted therefore
// moves every position in the middle of the frame: the status strip
// describes a revision the frame did not paint, and the editor ends the
// frame at a revision nothing on screen shows.
//
// Expected: the editor's revision after Frame is the one it painted.
func TestZZReview2FrameSyncsTwice(t *testing.T) {
	x := newHarness(t, numbered(30))
	x.setSel(0, selection.Caret(0))
	x.frame()
	src := &z2CountSource{buf: x.doc.Buf}
	x.ed.Src = src
	for at := 1; at <= 4; at++ {
		x.ed.sync()
		src.n, src.at = 0, at+1 // call 1 is Frame's own sync
		fired := false
		src.hook = func() { fired = true; z2Agent(t, x, 0, 0, "agent line\n") }
		c := x.frame()
		src.hook = nil
		if !fired {
			break
		}
		painted := ""
		for _, g := range c.glyphs {
			if strings.HasPrefix(g.text, "Ln ") {
				painted = g.text
			}
		}
		firstLine := ""
		for _, g := range c.glyphs {
			if strings.Contains(g.text, "line") {
				firstLine = g.text
				break
			}
		}
		t.Errorf("Snapshot call %d inside Frame: the buffer was read again after the text was laid out; text painted starts %q, status painted %q", at+1, firstLine, painted)
	}
}
