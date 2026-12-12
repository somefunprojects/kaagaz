package giosurface

import (
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// h7 review: the report that ends a composition the platform went on with
// (imegate.go nudge) names a caret "at an end of its composing range". That
// range is in the runes of the platform's old picture; the text reported
// with it is the truth. When the truth is shorter than that (an agent took
// text out, anywhere), the caret reported lies past the end of the text.
// Gio keeps it as its selection, the next key names it, the gate clamps it
// to the text's length, finds it is no longer the selection it told, and
// types the key by offset: at the end of the file, wherever the caret is.

// fableAgent is the agent's edit put into the buffer, as from another
// goroutine: the editor hears of it when it next syncs.
func fableAgent(t *testing.T, ed *view.Editor, from, to int, text string) {
	t.Helper()
	b := ed.Doc.Buf
	s := b.Snapshot()
	cs, err := change.New(s.Text().Len(), change.Replace{Start: from, End: to, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := b.Apply(buffer.Tx{Actor: view.Agent, Base: s.Rev(), Changes: cs}); err != nil || len(res.Conflicts) > 0 {
		t.Fatalf("agent edit refused: %v %v", err, res.Conflicts)
	}
}

// fableTypedAtCaret types one plain key and reports where it landed.
func fableTypedAtCaret(t *testing.T, g *imeRig, what string) {
	t.Helper()
	before := g.ed.Text()
	at := g.ed.Selections().Main().Head
	g.key("x")
	g.frame()
	got := g.ed.Text()
	want := before[:at] + "x" + before[at:]
	if got != want {
		t.Errorf("%s: the key typed with the caret at byte %d of %q made %q, want %q (discards %d)", what, at, before, got, want, g.w.discards)
	}
	if n := strings.Count(got, "x"); n != 1 {
		t.Errorf("%s: %d x in %q", what, n, got)
	}
}

// The person composes at the end of the file, presses elsewhere, and the
// input method's next update is in the same drain; the agent meanwhile took
// two lines out. The next key belongs at the caret the press set.
func TestFableH7KeyAfterPressLandsAtCaret(t *testing.T) {
	g := newIMERig(t, "aaaa\nbbbb\ncccc\ndddd\n", 0, 1, true)
	end := len(g.ed.Text())
	g.ed.SelectRange(nopHost{}, end, end)
	g.frame()
	g.compose("か")
	// the press, on the first line, then the input method goes on
	g.w.processEvent(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(40, 6), Time: 9 * time.Second})
	g.w.processEvent(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(40, 6), Time: 9*time.Second + time.Millisecond})
	g.w.setMarkedText("かな", noRange, noRange)
	fableAgent(t, g.ed, 5, 15, "") // "bbbb\ncccc\n" goes
	g.frame()
	if at := g.ed.Selections().Main().Head; at > 4 {
		t.Fatalf("the press put the caret at byte %d, not on the first line", at)
	}
	fableTypedAtCaret(t, g, "after the press")
}

// The person composes in the last lines; the agent deletes a block with the
// composition in it (cancelled, one line says so); the input method's next
// update arrives before the platform hears (it lands nowhere). The key
// after that belongs at the caret.
func TestFableH7KeyAfterAgentDeletedTheBlock(t *testing.T) {
	text := "aaaa\nbbbb\ncccc\ndddd\neeee\nffff\n"
	g := newIMERig(t, text, 0, 1, true)
	g.ed.SelectRange(nopHost{}, 22, 22) // in "eeee"
	g.frame()
	g.compose("か")
	fableAgent(t, g.ed, 5, 25+len("か"), "") // lines b..e go, the composition with them
	g.w.setMarkedText("かな", noRange, noRange)
	g.frame()
	if got := g.ed.Text(); strings.ContainsAny(got, "かな") {
		t.Fatalf("text %q: the cancelled composition is in it", got)
	}
	fableTypedAtCaret(t, g, "after the agent's deletion")
}

// A commit after a cancel was reported. The person composes at the very end
// of the file with the input method's caret at the start of its marked text
// (selectedRange 0, 0); the agent cuts into the marked text, the
// composition is cancelled and the line says so. The truth reported is then
// a prefix of the platform's picture with the same caret, so Gio is not
// contradicted and keeps its composition. Its next update names its
// composing range, which the gate clamps to the shorter text: the range
// collapses onto the selection and the update is typed as a plain key.
func TestFableH7UpdateAfterCancelAtTheEnd(t *testing.T) {
	g := newIMERig(t, "aaaa\n", 0, 1, true)
	g.ed.SelectRange(nopHost{}, 5, 5)
	g.frame()
	g.w.setMarkedText("かな", nsRange{location: 0, length: 0}, noRange)
	g.frame()
	if got := g.ed.Text(); got != "aaaa\nかな" {
		t.Fatalf("composing: %q", got)
	}
	fableAgent(t, g.ed, 8, 11, "") // な goes
	g.frame()
	if got := g.ed.Text(); got != "aaaa\n" {
		t.Fatalf("after the agent's cut the text is %q: the composition is not cancelled", got)
	}
	discarded := g.w.discards
	g.w.setMarkedText("かなに", noRange, noRange) // the input method goes on
	g.frame()
	g.w.insertText("仮名に", noRange) // and commits
	g.frame()
	g.frame()
	if got := g.ed.Text(); got != "aaaa\n" {
		t.Errorf("text %q, want %q: what was sent for the cancelled composition landed (Gio had discarded %d times before the update)", got, "aaaa\n", discarded)
	}
}
