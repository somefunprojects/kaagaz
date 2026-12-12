package view

// Review 1: targeted tests. Each failing test states one defect.

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// An agent's insert exactly at either end of the text being composed must
// not become part of the composition: the input method replaces the marked
// range on its next update and the agent's text would be destroyed.
// Editor.sync maps the marked range with (Left, Right) bias, which grows it
// over inserts at both ends.
func TestReview1IMEAgentAtMarkEdge(t *testing.T) {
	for _, atEnd := range []bool{false, true} {
		x := newHarness(t, "abc def\n")
		x.setSel(0, selection.Caret(4))
		x.ed.ReplaceText(4, 4, "k")
		x.ed.SetMarkedRange(4, 5)
		at := 4
		if atEnd {
			at = 5
		}
		if res, err := x.ed.AgentReplace(at, at, "AGENT"); err != nil || len(res.Conflicts) > 0 {
			t.Fatalf("agent insert refused: %v %v", err, res.Conflicts)
		}
		ms, me, ok := x.ed.MarkedRange()
		if !ok {
			t.Fatal("composition lost")
		}
		if got := x.ed.TextForRange(ms, me); got != "k" {
			t.Errorf("atEnd=%v: marked text is %q after the agent's insert, want %q", atEnd, got, "k")
		}
		x.ed.ReplaceText(ms, me, "か") // the input method's next update
		x.ed.SetMarkedRange(0, 0)
		if !strings.Contains(x.text(), "AGENT") {
			t.Errorf("atEnd=%v: the composition destroyed the agent's text: %q", atEnd, x.text())
		}
	}
}

// A composition with several cursors: the marked range is kept by adding
// the length change of ONE replacement to its end, but every cursor before
// the main one shifts it too. The range goes stale; when it ends past the
// text, MarkedRange (called by the backend every frame) panics.
func TestReview1IMESeveralCursors(t *testing.T) {
	x := newHarness(t, "aa\nbb\ncc\n")
	x.setSel(2, selection.Caret(2), selection.Caret(5), selection.Caret(8)) // main is the last
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("panic during a composition with three cursors: %v\ntext %q", p, x.text())
		}
	}()
	a, _ := x.ed.Selection()
	x.ed.ReplaceText(a, a, "k")
	x.wantText("aak\nbbk\ncck\n")
	_, h := x.ed.Selection()
	x.ed.SetMarkedRange(h-1, h)
	for _, cur := range []string{"か", "かん", "漢"} {
		ms, me, ok := x.ed.MarkedRange()
		if !ok {
			t.Fatalf("composition lost before %q", cur)
		}
		if got := x.ed.TextForRange(ms, me); !strings.ContainsAny(got, "kかん漢") || strings.Contains(got, "\n") {
			t.Fatalf("marked text is %q before the update to %q (text %q)", got, cur, x.text())
		}
		x.ed.ReplaceText(ms, me, cur)
		x.frame()
	}
	ms, me, _ := x.ed.MarkedRange()
	x.ed.ReplaceText(ms, me, "漢字")
	x.ed.SetMarkedRange(0, 0)
	x.wantText("aa漢字\nbb漢字\ncc漢字\n")
}

// The marked range is in the coordinates of Editor.rev, but the editor's own
// edits that do not come through ReplaceText (a paste event, which is not a
// key and so is not held back during a composition) do not move it.
func TestReview1IMEMarkSurvivesOwnPaste(t *testing.T) {
	x := newHarness(t, "abc def")
	x.setSel(0, selection.Caret(7))
	x.ed.ReplaceText(7, 7, "k")
	x.ed.SetMarkedRange(7, 8)
	x.click(0, 0, 1, 0)
	x.ed.Event(x.host, port.PasteEvent{Text: "PASTE"})
	ms, me, ok := x.ed.MarkedRange()
	if !ok {
		return // ending the composition on a click or paste is a fine answer too
	}
	if got := x.ed.TextForRange(ms, me); got != "k" {
		t.Errorf("after a paste elsewhere the marked text is %q, want %q (text %q)", got, "k", x.text())
	}
}

// While a composition is open no key reaches any keymap. If the marked
// range goes stale (above) or the input method never closes it, the
// keyboard is dead: there must be a way out (focus loss ends it, at least).
func TestReview1CompositionHasAWayOut(t *testing.T) {
	x := newHarness(t, "abc")
	x.ed.ReplaceText(0, 0, "k")
	x.ed.SetMarkedRange(0, 1)
	x.ed.Event(x.host, port.FocusEvent{Focused: false})
	x.ed.Event(x.host, port.FocusEvent{Focused: true})
	x.key(port.KeyRight, 0)
	x.key(port.KeyRight, 0)
	if x.sel() == "1" {
		t.Errorf("after losing and regaining focus the editor still thinks a composition is open: keys are swallowed")
	}
}

// cursor.lineStart goes to the end of the leading spaces and tabs without
// asking whether that is a caret stop. A combining mark after the
// indentation forms one cluster with the last space.
func TestReview1LineStartInsideCluster(t *testing.T) {
	x := newHarness(t, "  ́x\n")
	x.setSel(0, selection.Caret(5))
	x.do("cursor.lineStart")
	h := x.ed.Selections().Main().Head
	if !boundaries(x.text())[h] {
		t.Errorf("cursor.lineStart put the caret at %d, inside a grapheme cluster of %q", h, x.text())
	}
}

// charRight from 0 must visit exactly the grapheme boundaries of the text,
// and charLeft the same in reverse, for any text.
func TestReview1CharMotionVisitsEveryBoundary(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 400; i++ {
		txt := r1Text(r, r.Intn(40))
		x := newHarness(t, txt)
		var want []int
		for off := range boundaries(txt) {
			want = append(want, off)
		}
		sort.Ints(want)
		got := []int{0}
		for range len(txt) + 2 {
			if x.doArgs("cursor.charRight", Args{}) != Done {
				break
			}
			got = append(got, x.ed.Selections().Main().Head)
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("charRight over %q visits %v, want %v", txt, got, want)
		}
		got = []int{len(txt)}
		for range len(txt) + 2 {
			if x.doArgs("cursor.charLeft", Args{}) != Done {
				break
			}
			got = append(got, x.ed.Selections().Main().Head)
		}
		sort.Ints(got)
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("charLeft over %q visits %v, want %v", txt, got, want)
		}
		// word motions make progress and end at the ends
		for n := 0; x.doArgs("cursor.wordRight", Args{}) == Done; n++ {
			if n > len(txt)+2 {
				t.Fatalf("wordRight does not terminate on %q", txt)
			}
		}
		if h := x.ed.Selections().Main().Head; h != len(txt) {
			t.Fatalf("wordRight stops at %d of %d in %q", h, len(txt), txt)
		}
		for n := 0; x.doArgs("cursor.wordLeft", Args{}) == Done; n++ {
			if n > len(txt)+2 {
				t.Fatalf("wordLeft does not terminate on %q", txt)
			}
		}
		if h := x.ed.Selections().Main().Head; h != 0 {
			t.Fatalf("wordLeft stops at %d in %q", h, txt)
		}
	}
}

// Column memory: n lines down then n lines up, away from the first and last
// line, returns to the starting stop whatever lies between.
func TestReview1ColumnMemoryRoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	for i := 0; i < 300; i++ {
		var sb strings.Builder
		for range 12 {
			sb.WriteString(strings.ReplaceAll(strings.ReplaceAll(r1Text(r, r.Intn(12)), "\n", ""), "\r", ""))
			sb.WriteString("\n")
		}
		txt := sb.String()
		x := newHarness(t, txt)
		ls := r1Lines(txt)
		l := 1 + r.Intn(4)
		col := 0
		if n := len(ls[l].content); n > 0 {
			col = SnapStop(ls[l].content, r.Intn(n+1))
		}
		start := ls[l].start + col
		x.setSel(0, selection.Caret(start))
		n := 1 + r.Intn(5)
		x.doN("cursor.lineDown", n)
		if got := x.ed.pt(x.ed.Selections().Main().Head).Line; got != l+n {
			t.Fatalf("%d lines down from line %d is line %d", n, l, got)
		}
		x.doN("cursor.lineUp", n)
		if got := x.ed.Selections().Main().Head; got != start {
			t.Fatalf("down %d, up %d from %d ends at %d\ntext %q", n, n, start, got, txt)
		}
	}
}

// hookSource lets a test move the buffer's head between the editor's sync
// and what it does next: what a real agent writing from another goroutine
// does (the editor reads the head once per event and then works on it).
type hookSource struct {
	buf  *buffer.Buffer
	hook func()
}

func (s *hookSource) Snapshot() SourceSnapshot {
	snap := singleSnap{s.buf.Snapshot()}
	if h := s.hook; h != nil {
		s.hook = nil
		h()
	}
	return snap
}

// A scroll event that arrives while an agent is writing above: the editor
// has synced to revision N, the agent makes N+1, and setScroll adds the
// anchor marker with an offset of N to the head, N+1. The marker lands in
// other text and the view jumps: scroll anchoring fails exactly when it is
// needed. (AddMarker has no base revision; the view must stamp the offset
// or add the marker through the snapshot it computed it on.)
func TestReview1ScrollWhileAgentWritesAbove(t *testing.T) {
	x := newHarness(t, numbered(400))
	src := &hookSource{buf: x.doc.Buf}
	x.ed.Src = src
	x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 100 * 21}})
	x.frame()
	if got := x.ed.line(x.ed.TopLine()); got != "line 100" {
		t.Fatalf("top line %q", got)
	}
	src.hook = func() { // the agent inserts 50 lines at the top, from its own goroutine
		b := x.doc.Buf
		s := b.Snapshot()
		cs, _ := change.New(s.Text().Len(), change.Replace{Text: strings.Repeat("agent\n", 50)})
		if _, err := b.Apply(buffer.Tx{Actor: Agent, Base: s.Rev(), Changes: cs}); err != nil {
			t.Error(err)
		}
	}
	x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 2 * 21}}) // two lines down
	x.frame()
	if got := x.ed.line(x.ed.TopLine()); got != "line 102" {
		t.Errorf("after scrolling two lines while the agent inserted above, the top line is %q, want %q", got, "line 102")
	}
}

// The same interleaving for typing: the human's keystroke is rebased over
// the agent's insert. The text lands in the right place, but commit then
// maps the selection "like anyone's" through the human's own insert, with
// the caret's left bias: the caret stays BEFORE the character just typed,
// and the next one goes in front of it ("ab" comes out as "ba").
func TestReview1TypeWhileAgentWritesAbove(t *testing.T) {
	x := newHarness(t, numbered(50))
	src := &hookSource{buf: x.doc.Buf}
	x.ed.Src = src
	x.setSel(0, selection.Caret(strings.Index(x.text(), "line 30")))
	src.hook = func() {
		b := x.doc.Buf
		s := b.Snapshot()
		cs, _ := change.New(s.Text().Len(), change.Replace{Text: "agent\n"})
		b.Apply(buffer.Tx{Actor: Agent, Base: s.Rev(), Changes: cs})
	}
	x.doArgs("edit.insert", Args{Text: "X"})
	if !strings.Contains(x.text(), "Xline 30") {
		t.Errorf("typed text landed elsewhere: %q", x.text()[:60])
	}
	want := strings.Index(x.text(), "Xline 30") + 1
	if got := x.ed.Selections().Main().Head; got != want {
		t.Errorf("caret at %d, want %d", got, want)
	}
}

// A key sequence in progress: a wrong continuation is swallowed with a
// message (DECISIONS, Commands and input). Typed text is a continuation too.
func TestReview1PendingSequenceSwallowsTypedText(t *testing.T) {
	x := newHarness(t, "abc")
	x.cmd('K', 0)
	if x.ed.Input.Pending().Keys == "" {
		t.Fatal("cmd-K is not pending")
	}
	x.typ("x")
	if x.text() != "abc" {
		t.Errorf("cmd-K x typed the x: %q (a wrong continuation is to be swallowed with a message)", x.text())
	}
}

// Unbinding the only binding that starts with cmd-K must free cmd-K. The
// resolver still reports it as a prefix, so the key is held and the next
// one is swallowed as "not bound".
func TestReview1UnboundSequenceFreesItsPrefix(t *testing.T) {
	l, err := NewKeymapLayer(Source{Name: "user", Bindings: []Binding{{Keys: "cmd-k cmd-s"}}}, MacKeymap)
	if err != nil {
		t.Fatal(err)
	}
	if c := l.Claims(port.Stroke{Key: port.KeyRune, Rune: 'K', Mods: port.ModCmd}, Context{}); c != ClaimNo {
		t.Errorf("cmd-K is claimed (%d) although its only sequence is unbound", c)
	}
}

// Every command on awkward texts, with one cursor and several: no panic,
// selections stay valid.
func TestReview1EveryCommandOnAwkwardTexts(t *testing.T) {
	texts := []string{"", "\n", "\r\n", "\r", "a", "a\n", "a\r\nb", "́", "‍", "🇳🇱🇳", "\t", "a\rb", strings.Repeat("x", 3000)}
	for _, txt := range texts {
		for _, multi := range []bool{false, true} {
			for _, name := range Commands() {
				x := newHarness(t, txt)
				func() {
					defer func() {
						if p := recover(); p != nil {
							t.Errorf("%s on %q (multi=%v) panics: %v", name, txt, multi, p)
						}
					}()
					if multi {
						x.setSel(0, selection.Caret(0), selection.Caret(len(txt)), selection.Range{Anchor: len(txt) / 2, Head: len(txt)})
						x.ed.snapSelection(false)
					}
					a := Args{Count: 3}
					if c, _ := LookupCommand(name); c.declares("text") {
						a.Text = "x\r\ný"
					}
					x.doArgs(name, a)
					x.frame()
					x.doc.WaitSave()
					b := boundaries(x.text())
					for _, rg := range x.ed.Selections().Ranges() {
						if !b[rg.Anchor] || !b[rg.Head] {
							t.Errorf("%s on %q (multi=%v): selection %s is not on caret stops of %q", name, txt, multi, x.sel(), x.text())
						}
					}
				}()
			}
		}
	}
}
