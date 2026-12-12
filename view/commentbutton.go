package view

import (
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// The comment button (ruling R47.7): commenting does not depend on a key.
//
//   - While the pointer is over a line (its text or its gutter) a button
//     shows in the gutter of that line; a press and release on it asks the
//     pane to comment on the line (OnComment), and a press dragged up or
//     down the gutter from it comments on the lines between.
//   - With a selection, the button sits at the selection (the line of its
//     head) whatever the pointer is over, and comments on the selection.
//   - Nothing assumes hover (R27: touch devices have none). A press on the
//     gutter of a line shows the button there, and a long press on a line's
//     text does too; a press on the button where it shows is the click.
//
// Where it is: the comment cell, the square at the gutter's left end
// [0, commentW) (editor.go), which it shares with the comment marks
// (marks.go). Alone on a line, either has the whole cell as its target; a
// line showing both splits it, the marks the left half and the button the
// right, so each has a part no other target covers. The cell is the same
// width whether or not anything is in it: the text never moves.
//
// It lives in the text view, not in a pane, so that every pane that sets
// OnComment gets it the same way (the window, the embedded view, later the
// excerpts of a multibuffer).
//
// Frames: the button is part of the frame like the line numbers. A pointer
// move asks for a frame only when what the gutter would show changes (the
// line, or the pointer coming onto or off the button itself); a still
// pointer, or one moving along a line, asks for none.
type commentButton struct {
	ptr   port.Point // the pointer, in view coordinates, while ptrIn
	ptrIn bool       // a pointer hovers over the view (a mouse; never on touch)
	tapOK bool       // positions.btnAt.tap is where a press on the gutter or a long press showed it
	act   btnGesture
	lp    longPress
	shown btnShow   // what the last frame painted
	rect  port.Rect // where it painted the button itself (zero: not in view)
}

// btnGesture is a press on the button, until its release. Where it began
// and where the pointer is now are positions.btnAt.a and .b.
type btnGesture struct {
	on   bool
	sel  bool // the button of a selection: the release comments on it
	gone bool // the line pressed went while it was held
}

// longPress is a press on text that may turn out to be a long one; the
// place pressed is positions.btnAt.lp.
type longPress struct {
	on bool
	at port.Point
	t  time.Duration
}

// btnPlaces are the places in the text the button's gestures keep, as
// offsets of line starts: part of positions (state.go), moved by advance
// (btnFollowEdits), so that an edit while a finger shows the button or a
// drag is under way keeps them on their text.
type btnPlaces struct {
	tap  int // the line a tap or a long press showed the button on
	lp   int // the line a press on text began on (a long press, maybe)
	a, b int // a drag from the button: where it began, where the pointer is
}

// btnFollowEdits moves the button's places with an edit (advance). Each
// stands for the line the person pointed at, kept as its start: biased
// right, so that lines inserted exactly there (an agent's, above it) go
// before it and the place stays on the person's line.
func (e *Editor) btnFollowEdits(cs change.Set) {
	if g := &e.btn.act; g.on {
		_, kept := cs.MapPos(e.btnAt.a, rope.Right, change.TrackAfter)
		g.gone = g.gone || !kept
	}
	for _, p := range []*int{&e.btnAt.tap, &e.btnAt.lp, &e.btnAt.a, &e.btnAt.b} {
		*p, _ = cs.MapPos(*p, rope.Right, change.Simple)
	}
}

// lineOf is the line of off, clamped to the text.
func (e *Editor) lineOf(off int) int { return e.pt(max(0, min(off, e.text.Len()))).Line }

// longPressAfter is how long a press held still on a line shows the button.
const longPressAfter = 500 * time.Millisecond

// btnShow is what the gutter shows of the button: on line, of a selection,
// hot when the pointer is on it or it is being pressed, and the lines a..b
// a drag from it covers. It is computed for a frame (btnWant) and kept as
// what the last frame painted (commentButton.shown), only to be compared
// with what the next would paint: its lines are never used as places.
type btnShow struct {
	ok, sel, hot, drag bool
	line, a, b         int
}

// CommentHandler is told the range [from, to) of tv's text to comment on.
// It runs inside the pointer event that released the button. from < 0: what
// was pressed went while it was held.
type CommentHandler func(h port.Host, tv TextView, from, to int)

// btnOn reports whether the view has the button: the pane takes comments
// and the gutter is there to hold it.
func (e *Editor) btnOn() bool {
	return e.OnComment != nil && !e.NoGutter && e.charW > 0 && e.lineH > 0 && (e.CommentReady == nil || e.CommentReady())
}

// inBtnCol reports whether p (view coordinates) is in the comment column
// and not on a mark's part of it (a mark's target is the mark's).
func (e *Editor) inBtnCol(p port.Point) bool {
	if p.X < 0 || p.X >= e.commentW() || p.Y < 0 || p.Y >= e.viewH() {
		return false
	}
	if _, onExpand := e.ExpandAt(p); onExpand {
		return false // the expand control's (expandcontrol.go)
	}
	_, onMark := e.MarkAt(p)
	return !onMark
}

// btnPart is the part of the comment cell the button takes on a line:
// from left (the cell's, or its right half beside the expand control,
// expandLeft) to the cell's end, or the right half of that when the line
// also has marks.
func (e *Editor) btnPart(left float32, withMarks bool) (x0, x1 float32) {
	if withMarks {
		return (left + e.commentW()) / 2, e.commentW()
	}
	return left, e.commentW()
}

// lineAt returns the line whose row is under p (view coordinates). Off the
// view, in a box or a row block, or below the last line, there is none,
// unless clamp: then the nearest line in view.
func (e *Editor) lineAt(p port.Point, clamp bool) (int, bool) {
	if e.lineH <= 0 || e.tree.Err() != nil || e.text.LineCount() == 0 || (e.windowed() && e.win.Hide) {
		return 0, false
	}
	H := e.viewH()
	y := p.Y
	if clamp {
		y = max(e.bandBottom(), min(y, H-1))
	} else {
		if p.Y < 0 || p.Y >= H || p.X < 0 || p.X >= e.size.X || e.onBand(p) {
			return 0, false
		}
		if _, _, ok := e.BoxAt(p); ok {
			return 0, false
		}
	}
	al, ar, _ := e.anchorRow()
	hs := e.heights()
	Y := hs.RowTop(al, ar) + ToUnits(float64(e.snapPx(e.anchor.dy))) + ToUnits(float64(y))
	line, row := hs.RowAt(Y)
	if top := hs.RowTop(line, row); !clamp && (Y < top || Y >= top+hs.RowHeight(line)) {
		return 0, false
	}
	if e.windowed() {
		if line < e.win.First || line > e.win.Last {
			if !clamp {
				return 0, false
			}
			line = max(e.win.First, min(line, e.win.Last))
		}
	}
	return line, true
}

// selLine is the line the button of the selection m sits on: its head's,
// or, for a head at the start of a line that ends a selection (a triple
// click, lines selected with shift-down), the line before, the last one
// holding selected text.
func (e *Editor) selLine(m selection.Range) int {
	off := m.Head
	if off == m.To() && off > m.From() && e.pt(off).Col == 0 {
		off--
	}
	line := e.pt(off).Line
	if e.hiddenTo(line) >= 0 { // the last selected line is under a fold: its head (fold.go)
		f, _, _ := e.tree.HiddenRange(line)
		line = f - 1
	}
	return line
}

// btnWant is what the gutter is to show of the button, from the state now.
func (e *Editor) btnWant() btnShow {
	if !e.btnOn() {
		return btnShow{}
	}
	if g := e.btn.act; g.on {
		a, b := e.lineOf(e.btnAt.a), e.lineOf(e.btnAt.b)
		if g.sel {
			l := e.selLine(e.sel.Main())
			return btnShow{ok: true, sel: true, hot: true, line: l, a: l, b: l}
		}
		return btnShow{ok: true, hot: true, drag: true, line: a, a: min(a, b), b: max(a, b)}
	}
	if m := e.sel.Main(); !m.Empty() {
		l := e.selLine(m)
		hot := false
		if e.btn.ptrIn && e.inBtnCol(e.btn.ptr) {
			pl, ok := e.lineAt(e.btn.ptr, false)
			hot = ok && pl == l
		}
		return btnShow{ok: true, sel: true, hot: hot, line: l, a: l, b: l}
	}
	if e.btn.ptrIn {
		if l, ok := e.lineAt(e.btn.ptr, false); ok && e.btnLine(l) {
			return btnShow{ok: true, hot: e.inBtnCol(e.btn.ptr), line: l, a: l, b: l}
		}
		return btnShow{}
	}
	if e.btn.tapOK {
		if l := e.lineOf(e.btnAt.tap); e.btnLine(l) {
			return btnShow{ok: true, line: l, a: l, b: l}
		}
	}
	return btnShow{}
}

// btnLine reports whether line has the button of its own: not the empty
// line past the last line break (of an empty text, its one line), which
// holds no code to comment on (the comment key refuses it too).
func (e *Editor) btnLine(line int) bool {
	return e.text.LineStart(line) < e.text.Len()
}

// btnChanged asks for a frame if the gutter would now show the button
// otherwise than the last frame did. The pointer's shape is the window's
// (UnderAt, under.go).
func (e *Editor) btnChanged(h port.Host) {
	if e.btnWant() != e.btn.shown {
		h.Invalidate()
	}
}

// hoverAt follows the pointer while no button is down.
func (e *Editor) hoverAt(h port.Host, p port.Point) {
	defer e.bandCursor(h, p) // after the button's: the band's shape wins on it
	e.expandHover(h, p, true)
	if !e.btnOn() {
		return
	}
	e.btn.ptr, e.btn.ptrIn = p, true
	e.btn.tapOK = false // a pointer that hovers is not a finger
	e.btnChanged(h)
}

// PointerGone tells the view the pointer has left it (onto another pane,
// or out of the window): the button of the line it was over goes.
func (e *Editor) PointerGone(h port.Host) {
	if e.grip.setNear(false) {
		h.Invalidate()
	}
	e.expandHover(h, port.Point{}, false)
	if !e.btn.ptrIn {
		return
	}
	e.btn.ptrIn = false
	if e.btnOn() {
		e.btnChanged(h)
	}
}

// btnTakes reports whether a press at p (no modifier) is the button's, as
// the gutter shows it now: on the line the button is on, in its part of
// the comment cell, off a mark. btnPress acts on it, and the pointer's
// shape asks it (UnderAt): the one test for both.
func (e *Editor) btnTakes(p port.Point) (btnShow, bool) {
	if !e.btnOn() || p.X >= e.gutterW() {
		return btnShow{}, false
	}
	line, ok := e.lineAt(p, false)
	if !ok {
		return btnShow{}, false
	}
	if _, onMark := e.MarkAt(p); onMark {
		return btnShow{}, false
	}
	s := e.btnWant()
	return s, s.ok && e.inBtnCol(p) && line == s.line
}

// btnPress handles a press for the button. It reports whether the press
// was the button's (nothing else is to happen to it).
func (e *Editor) btnPress(h port.Host, ev port.PointerEvent) bool {
	e.btn.lp = longPress{}
	if !e.btnOn() || ev.Mods != 0 {
		return false
	}
	line, ok := e.lineAt(ev.Pos, false)
	if !ok {
		return false
	}
	ls := e.text.LineStart(line)
	if ev.Pos.X >= e.gutterW() { // on the text: it may be a long press
		e.btn.lp = longPress{on: true, at: ev.Pos, t: ev.Time}
		e.btnAt.lp = ls
		return false
	}
	if _, onMark := e.MarkAt(ev.Pos); onMark {
		return false // a mark's own target (marks.go)
	}
	if s, ok := e.btnTakes(ev.Pos); ok {
		e.btn.act = btnGesture{on: true, sel: s.sel}
		e.btnAt.a, e.btnAt.b = ls, ls
		e.edge = edgeScroll{pos: ev.Pos} // held at the top or bottom, the view scrolls (pointer.go)
		e.btnChanged(h)
		return true
	}
	// Any other press on the gutter shows the button on its line: on a
	// touch screen, which has no hover, that is how it is found. In the
	// button's part it only shows it; left of it (the mark column of a
	// line with no mark) it also does what it always did (the caret to the
	// line). The press is the button's only if the button now shows on its
	// line: otherwise (a selection keeps its button where it is) it does
	// what it always did, so that no press on the gutter is dead.
	e.btnAt.tap, e.btn.tapOK = ls, true
	e.btnChanged(h)
	s := e.btnWant()
	return e.inBtnCol(ev.Pos) && s.ok && !s.sel && s.line == line
}

// btnDrag handles a drag for the button: it reports whether the gesture is
// the button's.
func (e *Editor) btnDrag(h port.Host, ev port.PointerEvent) bool {
	if lp := &e.btn.lp; lp.on {
		dx, dy := ev.Pos.X-lp.at.X, ev.Pos.Y-lp.at.Y
		if dx*dx+dy*dy > e.charW*e.charW {
			lp.on = false
		}
	}
	g := &e.btn.act
	if !g.on {
		return false
	}
	if !g.sel {
		e.edge.pos = ev.Pos
		e.btnFollow(h, ev.Pos)
	}
	return true
}

// btnDragging reports whether a drag from the comment button (not a
// selection's) is under way: like a selection drag, it scrolls the view
// when held at the top or bottom edge (edgeScroll).
func (e *Editor) btnDragging() bool { return e.btn.act.on && !e.btn.act.sel }

// btnFollow moves the far end of a drag from the button to the line under
// p, or the nearest line in view.
func (e *Editor) btnFollow(h port.Host, p port.Point) {
	if l, ok := e.lineAt(p, true); ok && l != e.lineOf(e.btnAt.b) {
		e.btnAt.b = e.text.LineStart(l)
		e.btnChanged(h)
	}
}

// btnRelease handles a release for the button: it reports whether the
// gesture was the button's. A release on the button comments; so does one
// anywhere after a drag from it.
func (e *Editor) btnRelease(h port.Host, ev port.PointerEvent) bool {
	if lp := e.btn.lp; lp.on {
		e.btn.lp = longPress{}
		if ev.Time-lp.t >= longPressAfter && lp.t > 0 {
			e.btnAt.tap, e.btn.tapOK = e.btnAt.lp, true
			e.btnChanged(h)
		}
	}
	g := e.btn.act
	if !g.on {
		return false
	}
	e.btn.act = btnGesture{}
	e.btnChanged(h)
	if e.OnComment == nil {
		return true
	}
	tv := TextView{Rev: e.rev, Text: e.text, Selections: e.sel}
	if g.gone || g.sel && e.sel.Main().Empty() {
		e.OnComment(h, tv, -1, -1) // what was pressed is gone
		return true
	}
	if g.sel {
		e.OnComment(h, tv, e.sel.Main().From(), e.sel.Main().To())
		return true
	}
	a, b := e.lineOf(e.btnAt.a), e.lineOf(e.btnAt.b)
	a, b = min(a, b), max(a, b)
	e.OnComment(h, tv, e.text.LineStart(a), e.text.LineEnd(b))
	return true
}

// paintButton paints the button's part of the comment cell of line, whose
// rows in view run from top to bot; rowH is the height of line's first row;
// first says the line's first row is among them (the button itself stands
// beside the first row, like the number); withMarks that the line has marks
// (they keep the left half); left where its part of the cell begins
// (btnPart).
func (e *Editor) paintButton(c port.Canvas, s btnShow, line int, top, bot, rowH float32, first, withMarks bool, left float32) {
	if s.drag && line >= s.a && line <= s.b { // the cells a drag from it covers
		c.Fill(port.R(0, top, e.commentW(), bot), e.Theme.Tints.Selection)
	}
	if line != s.line || !first {
		return
	}
	x0, x1 := e.btnPart(left, withMarks)
	bh := min(e.lineH, rowH)
	bTop := e.snapPx(top + (rowH-bh)/2)
	inset := e.snapPx(min(x1-x0, bh) * 0.12)
	bg, fg := e.Theme.Tints.Pill, e.Theme.Secondary
	if s.hot || s.sel {
		bg, fg = e.Theme.Tints.Selection, e.Theme.You
	}
	r := port.R(e.snapPx(x0+inset), bTop+inset, e.snapPx(x1-inset), bTop+bh-inset)
	c.Fill(r, bg)
	cx, cy := e.snapPx((r.Min.X+r.Max.X)/2), e.snapPx(bTop+bh/2)
	arm := min(r.Dx(), r.Dy()) * 0.3
	w := max(2, arm*0.4)
	Plus(c, port.Point{X: cx, Y: cy}, arm, w, fg)
	e.btn.rect = r
}

// CommentButton reports the line (0-based) the last frame painted the
// comment button on, and a point on it in view coordinates. sel says it is
// the button of a selection.
func (e *Editor) CommentButton() (line int, at port.Point, sel, ok bool) {
	s := e.btn.shown
	if !s.ok || e.btn.rect.Dx() <= 0 {
		return 0, port.Point{}, false, false
	}
	r := e.btn.rect
	return s.line, port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}, s.sel, true
}

// CommentButtonHot reports whether the pointer is on the comment button
// the last frame painted (its square, not a mark beside it or the blank
// cell of a wrapped line's later row), or a press on it is held: the pane
// names its command then.
func (e *Editor) CommentButtonHot() bool {
	r := e.btn.rect
	if !e.btn.shown.ok || r.Dx() <= 0 {
		return false
	}
	p := e.btn.ptr
	return e.btn.act.on || e.btn.ptrIn && p.X >= r.Min.X && p.X < r.Max.X && p.Y >= r.Min.Y && p.Y < r.Max.Y
}

// CommentButtonAt reports whether a press at p (view coordinates) would
// be a press on the comment button the last frame painted, and the line it
// is on.
func (e *Editor) CommentButtonAt(p port.Point) (line int, ok bool) {
	s := e.btnWant()
	if !s.ok || !e.inBtnCol(p) {
		return 0, false
	}
	if _, onMark := e.MarkAt(p); onMark {
		return 0, false
	}
	l, ok := e.lineAt(p, false)
	if !ok || l != s.line {
		return 0, false
	}
	return l, true
}
