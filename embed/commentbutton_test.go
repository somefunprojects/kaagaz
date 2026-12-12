package embed

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// The comment button (R47.7) in the embedded view: the same pointer events
// through the same port as the window, no key. With a selection the button
// sits at it and comments on it; without one, the pointer over a line shows
// it there.
func TestCommentButtonEmbedded(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{From: 3, To: 5})
	r.state("selection 3-5", func(s State) bool { return s.Selection == Lines{3, 5} })

	button := func(what string, want int, wantSel bool) port.Point {
		t.Helper()
		var p port.Point
		waitFor(t, what, func() bool {
			ok := false
			r.sf.on(func(port.Client, port.Host) {
				l, at, sel, shown := r.ed.cl.ws.Load().CommentButton()
				ok, p = shown && l == want && sel == wantSel, at
			})
			return ok
		})
		return p
	}
	composer := func(what string, first, last int) {
		t.Helper()
		waitFor(t, what, func() bool {
			ok := false
			r.sf.on(func(port.Client, port.Host) {
				f, l, open := r.ed.cl.ws.Load().ComposerLines()
				ok = open && f == first && l == last
			})
			return ok
		})
	}
	click := func(p port.Point) {
		r.sf.event(port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
		r.sf.event(port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	}

	p := button("the button at the selection", 5, true)
	click(p)
	composer("the box on the selection", 3, 5)
	r.state("the caret in the box", func(s State) bool { return s.CaretIn == "comment" && s.Pane == "comment" })
	r.state("no button while the box is open", func(s State) bool { return s.CommentButton.Line == 0 })
	r.typeOK("about these lines")
	r.sf.key(port.KeyEnter, 0)
	r.state("the draft, the caret back in the file", func(s State) bool { return s.Drafts == 1 && s.CaretIn == "file" })

	// no selection: the pointer over line 5's text shows the button there
	r.sf.key(port.KeyUp, 0) // collapses the selection
	r.sf.event(port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: p.X + 120, Y: p.Y}})
	q := button("the button follows the pointer", 5, false)
	r.state("State.CommentButton names it", func(s State) bool { return s.CommentButton.Line == 5 })
	click(q)
	// line 5 is covered by the draft on 3-5: the line gesture opens that
	// draft, not a second box (R56a)
	composer("the draft over line 5", 3, 5)
	r.state("the caret in the box again", func(s State) bool { return s.CaretIn == "comment" })
}
