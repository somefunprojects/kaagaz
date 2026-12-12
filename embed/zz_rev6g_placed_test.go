package embed

// Sixth review of G (R84): the one "placed" flag (view.Editor.placed) against
// a person working normally. Promise 6: pressing, typing their own edits,
// then the comment key after the frame painted, is never refused.

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// r6Keyed: the comment key, after the frame painted, must open a box on the
// caret's line and the comment must reach Deliver as want.
func (p *ev12) r6Keyed(how string, want ev12Want) {
	p.t.Helper()
	p.settle()
	p.commentKey()
	if !p.composing() {
		p.t.Fatalf("REFUSED IN ORDINARY USE: %s, the frame painted, then the comment key: %q", how, p.note())
	}
	p.say(g84Words)
	p.send()
	p.wantOne(want)
}

// The embedded default is LayoutFile: one pane at a time. The person presses
// line 10 in the file, looks at the review (cmd-shift-G), comes back with
// cmd-shift-E. The file is painted with the caret where the person put it,
// untouched. Every frame that showed the review ran ForgetAim(false) on the
// file's editor (frame.go: "a tab this frame did not paint"), which clears
// placed for good: painting it again does not restore it (only a jump's
// caret is restored). The comment key then says "the editor moved the
// caret or the agent changed its lines", though nobody did.
func TestZZRev6gReviewAndBackThenKey(t *testing.T) {
	root, head := r4Roots()[0].mk(t)
	p := ev12New(t, root, head, "")
	p.into(ev12File, r4File)
	p.press(p.r4Line(10, "target new"), 1, 0)
	p.reviewKey()
	p.sf.chord('\\', port.ModAlt) // back to the file
	p.settle()
	p.r6Keyed("press line 10, look at the review, back to the file", r4At(10, "target new"))
}

// The same in a split layout made narrow: the file pane gets no room while
// the review has the keys, then gets it back.
func TestZZRev6gNarrowSplitReviewAndBackThenKey(t *testing.T) {
	root, head := r4Roots()[0].mk(t)
	p := ev12New(t, root, head, "", ev12Size(220, 700), ev12With(func(o *Options) { o.Layout = LayoutSplit }))
	p.into(ev12File, r4File)
	p.press(p.r4Line(10, "target new"), 1, 0)
	p.reviewKey()
	p.sf.chord('\\', port.ModAlt)
	p.settle()
	p.r6Keyed("narrow split: press line 10, the review, back to the file", r4At(10, "target new"))
}

// The person places the caret on line 10, the agent changes another part
// of line 10 (on disk, polled in), the person keeps typing on line 10 (own
// edits), the frame paints. The caret is where the person typed: promise 6
// lists typing as the person's own work. Typing never sets placed (own
// edits keep the flag as it was), so the key refuses until a press.
func TestZZRev6gTypingAfterAgentEditOnLineThenKey(t *testing.T) {
	root, head := r4Roots()[0].mk(t)
	p := ev12New(t, root, head, "")
	p.into(ev12File, r4File)
	_, end := p.seeLine(10, "target new")
	p.press(port.Point{X: end.X + 40, Y: end.Y}, 1, 0) // the end of line 10
	p.agent(r4File, replaceLine(r4Now, 10, "agent target new"))
	p.typeOK(" mine")
	p.settle()
	p.r6Keyed("agent edits line 10, the person types on line 10", r4At(10, "agent target new mine"))
}

func replaceLine(text string, line int, with string) string {
	out, n := []byte{}, 1
	start := 0
	for i := 0; i <= len(text); i++ {
		if i == len(text) || text[i] == '\n' {
			if n == line {
				out = append(out, with...)
			} else {
				out = append(out, text[start:i]...)
			}
			if i < len(text) {
				out = append(out, '\n')
			}
			start, n = i+1, n+1
		}
	}
	return string(out)
}

// r6Both delivers two events in one turn of the UI goroutine: no frame can
// paint between them (keys queued faster than a frame, as a typist's are).
func (p *ev12) r6Both(a, b port.Event) {
	p.sf.on(func(c port.Client, h port.Host) {
		c.Event(h, a)
		c.Event(h, b)
	})
	p.frame()
}

// The host opens the file the person is reading, with no lines (an agent's
// tool touched it; a link to the file): show() keeps the tab, nothing moves,
// the frame paints the caret where the person put it. showAt still runs
// ForgetAim(false), which clears placed for good: the key refuses with
// "the editor moved the caret", though nothing moved.
func TestZZRev6gHostOpenSameFileNoLinesThenKey(t *testing.T) {
	root, head := r4Roots()[0].mk(t)
	p := ev12New(t, root, head, "")
	p.into(ev12File, r4File)
	p.press(p.r4Line(10, "target new"), 1, 0)
	p.open(r4File, Lines{})
	p.settle()
	p.r6Keyed("press line 10, the host opens the same file (no lines)", r4At(10, "target new"))
}

// The agent adds two lines right above the person's line (the commonest
// agent edit: whole lines inserted). The person's line is untouched; it is
// now line 12, painted, caret on it. othersFollow counts an insert at the
// line's start as an edit on the line (r.Start == r.End == a), so the key
// refuses.
func TestZZRev6gAgentInsertsLinesAboveThenKey(t *testing.T) {
	root, head := r4Roots()[0].mk(t)
	p := ev12New(t, root, head, "")
	p.into(ev12File, r4File)
	p.press(p.r4Line(10, "target new"), 1, 0)
	p.agent(r4File, replaceLine(r4Now, 10, "added one\nadded two\ntarget new"))
	p.r6Keyed("press line 10, the agent inserts two lines above it", r4At(12, "target new"))
}

// The agent edits a far line (line 2): nothing on the person's line.
func TestZZRev6gAgentEditsFarLineThenKey(t *testing.T) {
	root, head := r4Roots()[0].mk(t)
	p := ev12New(t, root, head, "")
	p.into(ev12File, r4File)
	p.press(p.r4Line(10, "target new"), 1, 0)
	p.agent(r4File, replaceLine(r4Now, 2, "bodyB changed"))
	p.r6Keyed("press line 10, the agent edits line 2", r4At(10, "target new"))
}

// The review pane and the multibuffer, round trip through the file pane in
// the default one-pane layout: press line 10 there, cmd-alt-\ to the file side and back (tabs-a; was
// cmd-shift-E and cmd-shift-G), painted, the key.
func TestZZRev6gPaneRoundTripThenKey(t *testing.T) {
	for _, s := range []ev12Surface{ev12Multi, ev12Review} {
		t.Run(string(s), func(t *testing.T) {
			root, head := r4Roots()[0].mk(t)
			p := ev12New(t, root, head, "")
			p.into(s, r4File)
			p.press(p.r4Line(10, "target new"), 1, 0)
			p.sf.chord('\\', port.ModAlt)
			p.settle()
			p.sf.chord('\\', port.ModAlt)
			p.settle()
			p.r6Keyed("press line 10, to the file and back", r4At(10, "target new"))
		})
	}
}

// The selection's +: the person drags over "target new" on line 10, looks
// at the review and comes back (one-pane layout); the frame paints the
// selection and its +; the person presses that +. A press on a control the
// latest frame painted at the person's own selection is refused.
func TestZZRev6gSelectionPlusAfterRoundTrip(t *testing.T) {
	root, head := r4Roots()[0].mk(t)
	p := ev12New(t, root, head, "")
	p.into(ev12File, r4File)
	a, b := p.seeLine(10, "target new")
	p.drag(a, b)
	p.reviewKey()
	p.sf.chord('\\', port.ModAlt)
	p.settle()
	var at port.Point
	var sel, ok bool
	p.ui(func(ws *ui.Workspace) { _, at, sel, ok = ws.CommentButton() })
	if !ok || !sel {
		t.Fatalf("no selection button painted (ok %v sel %v)", ok, sel)
	}
	p.press(at, 1, 0)
	if !p.composing() {
		t.Fatalf("REFUSED IN ORDINARY USE: select line 10's text, the review and back, press the selection's +: %q", p.note())
	}
	p.say(g84Words)
	p.send()
	p.wantOne(r4At(10, "target new"))
}
