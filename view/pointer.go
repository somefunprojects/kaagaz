package view

import (
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// dragState is a selection gesture in progress. A drag extends from the
// range the press made, by the unit the press chose: characters after a
// single click, words after a double click, lines after a triple click.
// The range it extends is the main range of the selection; the other ranges
// (kept by an alt-click) are untouched. dragState is part of positions:
// idx is that range's index in the selection set and where the gesture
// began is positions.drag, and both are moved by advance with the text.
type dragState struct {
	on   bool
	unit int // 1 character, 2 word, 3 line
	idx  int // always sel.MainIndex(): see positions.gesture
}

// unitAt returns the word (unit 2) or line with its terminator (unit 3)
// around off: the same text objects the selection commands use.
//
// A triple click selects the line WITH its line ending, so the caret (the
// head) lands at the start of the next line. That is intended and is what
// common editors do (VS Code, Sublime, Xcode): deleting or cutting the
// selection removes the whole line, and dragging by lines joins whole lines.
// Do not "fix" it to stop before the line ending (view/DECISIONS.md, "Triple
// click").
func (e *Editor) unitAt(off, unit int) (a, b int) {
	o := TextObjects["word"]
	if unit == 3 {
		o = TextObjects["line"]
	}
	r, _ := o.Fn(e.motionCtx(1), selection.Caret(off), false)
	return r.From(), r.To()
}

func (e *Editor) pointer(h port.Host, ev port.PointerEvent) {
	if e.lanePointer(h, ev) {
		return // the scrollbar's: never the text's (scrollbar.go)
	}
	switch ev.Kind {
	case port.PointerPress:
		e.caretPin = caretPin{}
		e.bandPress = e.onBand(ev.Pos)
		if e.bandPress { // the sticky header's: its release jumps, nothing else (sticky.go)
			e.gesture.on, e.edge, e.btn.lp = false, edgeScroll{}, longPress{}
			h.RequestFocus()
			return
		}
		if _, _, ok := e.BoxAt(ev.Pos); ok {
			return // a box is the pane's: no caret goes there (box.go)
		}
		if !e.embedded {
			if _, ok := e.NoteRowAt(ev.Pos); ok {
				return // a note row is the pane's: no caret goes there
			}
			if _, _, ok := e.BlockRowAt(ev.Pos); ok {
				return // a removed row is read-only: no caret goes there
			}
		}
		if e.foldPress(h, ev) {
			return // the gutter's fold caret (fold.go)
		}
		if e.btnPress(h, ev) {
			return // the comment button's (commentbutton.go)
		}
		e.endComposition()
		h.RequestFocus()
		e.msg = ""
		off, up := e.hit(ev.Pos)
		unit := (max(ev.Clicks, 1)-1)%3 + 1
		var ups []int // carets shown at the end of a soft-wrapped row
		if ev.Mods&port.ModAlt != 0 && e.upRev == e.rev {
			ups = append(ups, e.up...)
		}
		if up && unit == 1 {
			ups = append(ups, off)
		}
		r := selection.Caret(off)
		if unit > 1 {
			a, b := e.unitAt(off, unit)
			r = selection.Range{Anchor: a, Head: b}
		}
		rs := []selection.Range{r}
		switch {
		case ev.Mods&port.ModShift != 0: // extend the main range to the click
			m := e.sel.Main()
			r = selection.Range{Anchor: m.Anchor, Head: off}
			rs = e.sel.Ranges()
			rs[e.sel.MainIndex()] = r
			e.setSel(e.sel.MainIndex(), rs...)
		case ev.Mods&port.ModAlt != 0: // one more cursor; on an existing caret, one fewer
			rs = e.sel.Ranges()
			removed := false
			if unit == 1 && len(rs) > 1 {
				for i, x := range rs {
					if x.Empty() && x.Head == off {
						rs = append(rs[:i], rs[i+1:]...)
						e.setSel(len(rs)-1, rs...)
						removed = true
						break
					}
				}
			}
			if removed {
				e.goalsOK = false
				e.touched(h, 0)
				e.revealClick = true
				return
			}
			rs = append(rs, r)
			e.setSel(len(rs)-1, rs...)
		default:
			e.setSel(0, r)
		}
		e.setUp(ups...)
		line, _ := e.rowAtY(ev.Pos.Y)
		// the pressed range is the main one; a press on a grid is a click
		// only (mdtable.go): its drag would read the source's x under the grid
		e.gesture = dragState{on: e.gridHit(line) == nil, unit: unit, idx: e.sel.MainIndex()}
		e.drag = r
		e.edge = edgeScroll{pos: ev.Pos}
	case port.PointerDrag:
		if e.bandPress {
			return
		}
		if e.btnDrag(h, ev) {
			return
		}
		if !e.gesture.on {
			return
		}
		e.edge.pos = ev.Pos
		e.dragTo(ev.Pos)
	case port.PointerRelease:
		if e.bandPress {
			e.bandPress = false
			if e.onBand(ev.Pos) {
				e.bandJump(h)
			}
			return
		}
		e.gesture.on = false
		e.edge = edgeScroll{}
		e.btnRelease(h, ev)
		return
	case port.PointerMove:
		if e.grip.setNear(e.InLane(ev.Pos)) {
			h.Invalidate() // the thumb brightens near the pointer
		}
		e.hoverAt(h, ev.Pos)
		return
	case port.PointerLeave:
		e.PointerGone(h)
		return
	default:
		return
	}
	e.goalsOK = false
	e.touched(h, 0) // no context margin: a click near an edge must not scroll the view
	e.revealClick = true
}

// CancelPress ends what a press began when its release will not come here
// (the pane shows something else now): nothing is selected or commented.
func (e *Editor) CancelPress() {
	e.gesture.on, e.edge, e.bandPress, e.grip.on = false, edgeScroll{}, false, false
	e.btn.act, e.btn.lp = btnGesture{}, longPress{}
}

// dragTo extends the range the gesture in progress is dragging to the caret
// stop under p (a view point; one outside the text area means its nearest
// row).
func (e *Editor) dragTo(p port.Point) {
	off, up := e.hit(p)
	o := e.drag
	r := selection.Range{Anchor: o.Anchor, Head: off}
	if e.gesture.unit > 1 {
		a, b := e.unitAt(off, e.gesture.unit)
		if off < o.From() {
			r = selection.Range{Anchor: o.To(), Head: a}
		} else {
			r = selection.Range{Anchor: o.From(), Head: max(b, o.To())}
		}
	}
	// The range being dragged is the main range, whatever happened to
	// the selection since the press: an edit by anyone that merged
	// ranges kept the main one main (selection.Set.Map).
	rs := e.sel.Ranges()
	main := e.sel.MainIndex()
	rs[main] = r
	e.setSel(main, rs...) // ranges it grew over are merged into it, and it stays main
	if up && e.gesture.unit == 1 {
		e.setUp(off)
	}
}

// ---------------------------------------------------------------- drag autoscroll

// edgeScroll is the autoscroll of a drag selection at the top and bottom of
// the text area. While the button is held and the pointer is at or beyond
// either edge, every frame scrolls the view by rate x elapsed time, the rate
// growing with the distance past the edge, and extends the dragged range to
// the row now at that edge. It stops when the button is released or the
// pointer comes back inside. A wheel scroll during a drag (redo) extends the
// range to the row now under the still pointer.
//
// The clock is the frame's: FrameInfo.Now, and the next tick is asked for
// with Host.InvalidateAt. A test advances time by building frames at later
// times; nothing here reads the wall clock or starts a timer of its own.
type edgeScroll struct {
	pos  port.Point // the pointer during the gesture, view coordinates
	last time.Time  // frame time of the last tick; zero: not scrolling
	redo bool
}

const (
	edgeLinesPerSec = 8.0                   // at the edge itself
	edgeLinesPerPx  = 0.25                  // added per px past the edge: 50 px out is 20.5 lines/s
	edgeTick        = 16 * time.Millisecond // asked-for frame interval while scrolling
	edgeMaxStep     = 100 * time.Millisecond
)

// edgeDir says whether the gesture's pointer is at or past the top (-1) or
// bottom (+1) of the text area, and how far past it in px.
func (e *Editor) edgeDir() (dir int, dist float32) {
	if !e.gesture.on && !e.btnDragging() {
		return 0, 0
	}
	y, bottom, top := e.edge.pos.Y, e.viewH()-1, e.bandBottom() // the band is no row (sticky.go)
	switch {
	case bottom <= 0:
		return 0, 0
	case y <= top:
		return -1, top - y
	case y >= bottom:
		return 1, y - bottom
	}
	return 0, 0
}

// edgeScrollTick scrolls the view for the time since the last tick, before
// the frame settles its layout, and reports whether the dragged range must
// then be extended (dragTo at edge.pos).
func (e *Editor) edgeScrollTick(h port.Host, now time.Time) bool {
	redo := e.edge.redo && (e.gesture.on || e.btnDragging())
	e.edge.redo = false
	dir, dist := e.edgeDir()
	if dir == 0 || e.lineH <= 0 {
		e.edge.last = time.Time{}
		return redo
	}
	h.InvalidateAt(now.Add(edgeTick))
	if e.edge.last.IsZero() || !now.After(e.edge.last) {
		if e.edge.last.IsZero() {
			e.edge.last = now
		}
		return redo
	}
	dt := min(now.Sub(e.edge.last), edgeMaxStep)
	e.edge.last = now
	px := float64(e.lineH) * (edgeLinesPerSec + edgeLinesPerPx*float64(dist)) * dt.Seconds()
	e.scrollBy(ToUnits(float64(dir) * px))
	return true
}
