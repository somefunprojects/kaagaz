package view

import (
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// The expand control (the owner: "review doesn't have the show more lines
// thing?"): an excerpt that stops short of its file shows so in the gutter
// of its edge rows, and a press there shows more lines that way.
//
//   - Where: the comment cell (editor.go) of the window's first line, on
//     its first row, when lines remain above (▲); of its last line, on its
//     last row, when lines remain below (▼). The control takes the cell's
//     left half; on that row the comment button and the marks share the
//     right half as they share a whole cell elsewhere (btnPart, paintMarks;
//     a wrapped last line's ▼ is on its last row, the button on its first).
//     A line both first and last on one row has ▲ in the upper half of
//     that left half and ▼ in the lower. Nothing else moves: the cell is
//     there on every line. Shown while the middle of its row is in view
//     (below the sticky band): a row scrolled mostly away has none.
//   - When: More (the pane's, per item) says lines remain that way; the
//     empty line after the file's last line break is none. No More, no
//     control: a copy, a whole file.
//   - What: a press is the List's (List.OnExpand), which keeps the line
//     next to the control where it is (HoldLine) and asks the pane for the
//     step the keys take (excerpt.expandAbove / expandBelow).
//
// Always painted while it applies (not on hover): a hover only brightens
// it, and the pane names its command and how many lines remain in the key
// strip (ExpandHot, ExpandCount).
//
// The target is the control's whole part of the cell, the full height of
// its row (clipped to the view), not the glyph: the cell's left half,
// which the comment button never takes on that row, hovered or not, so
// nothing moves under the pointer as the + comes and goes. A press finds
// it from the layout as it is (ExpandAt, expandRects), the frame paints
// it from the same, before it decides the button (btnWant): the two
// never disagree on where it is. Only a press with no modifier, of the
// primary button, is the control's (List.pointer), as with the +.
type expandCtl struct {
	// r are the targets the last frame painted, ▲ then ▼ (zero: none), in
	// view (expandRects' hit)
	r     [2]port.Rect
	ptr   port.Point // the pointer, in view coordinates, while ptrIn
	ptrIn bool
	hot   [2]bool // what the last frame painted hot: ▲, ▼
}

// expandOpts is what a pane gives a windowed editor for the control.
type expandOpts struct {
	// More, if set, says how many lines the window could still show above
	// its first line and below its last in snap (an excerpt short of its
	// file): the control shows where one is above 0.
	More func(snap *buffer.Snapshot) (above, below int)
}

// expandCounts is how many lines remain above the window's first line and
// below its last that the control would show (More, less the empty line
// past the last line break, which holds nothing to show); 0 and 0 where
// the editor has no control.
func (e *Editor) expandCounts() (above, below int) {
	if e.More == nil || e.NoGutter || !e.windowed() || e.win.Hide || e.snap == nil { // counts, not places: no font needed (a new theme's, before its frame)
		return 0, 0
	}
	n := e.text.LineCount()
	if n == 0 {
		return 0, 0
	}
	a, b := e.More(e.snap)
	last := max(0, min(e.win.Last, n-1))
	if b > 0 && last+b == n-1 && n > 1 && e.text.LineStart(n-1) == e.text.Len() {
		b--
	}
	return max(0, a), max(0, b)
}

// expandLines is the lines that carry ▲ and ▼ now (-1: none).
func (e *Editor) expandLines() (up, down int) {
	up, down = -1, -1
	a, b := e.expandCounts()
	n := e.text.LineCount()
	if a > 0 {
		up = max(0, min(e.win.First, n-1))
	}
	if b > 0 {
		down = max(0, min(e.win.Last, n-1))
	}
	return
}

// ExpandCount is how many lines remain that way (above, or below) for
// the control to show: the pane's hint says it.
func (e *Editor) ExpandCount(above bool) int {
	e.sync()
	a, b := e.expandCounts()
	if above {
		return a
	}
	return b
}

// expandHalf is the right edge of the control's half of the comment cell
// and the left edge of the half the button and the marks keep beside it:
// one value, on a whole pixel, so the two never overlap (an odd cell).
func (e *Editor) expandHalf() float32 { return e.snapPx(e.commentW() / 2) }

// expandRects is where the controls are now, from the layout as it is
// (not the last frame's: a press Aim moved, R84, or a frame about to
// paint, find them where they are): ▲ then ▼, as painted (paint: the
// whole part of the row) and as pressed (hit: that part clipped to the
// view, below the sticky band). A control whose row's middle is out of
// the view, or under the band, is neither: a sliver of a row is no
// control, nor is a row mostly scrolled away. up and down are its lines
// (expandLines).
func (e *Editor) expandRects() (up, down int, paint, hit [2]port.Rect) {
	up, down = e.expandLines()
	if up < 0 && down < 0 {
		return
	}
	hs := e.heights()
	half := e.expandHalf()
	lo, hi := e.bandBottom(), e.viewH()
	for k, ln := range [2]int{up, down} {
		if ln < 0 {
			continue
		}
		rows := max(1, hs.Rows(ln))
		row := 0
		if k == 1 {
			row = rows - 1
		}
		top, rh := e.rowTop(ln, row), float32(hs.RowHeight(ln).Px())
		if rh <= 0 {
			rh = e.lineH
		}
		if up == down && rows == 1 { // both on one row: ▲ the upper half, ▼ the lower
			rh /= 2
			if k == 1 {
				top += rh
			}
		}
		y0, y1 := e.snapPx(top), e.snapPx(top+rh)
		if mid := (y0 + y1) / 2; mid < lo || mid >= hi {
			continue
		}
		paint[k] = port.R(0, y0, half, y1)
		hit[k] = port.R(0, max(y0, lo), half, min(y1, hi))
	}
	return
}

// expandLeft is the left edge of the part of line's comment cell the
// comment button and the marks share (both sit on the line's first row),
// with up and down the control lines and paint the controls this frame
// paints (expandRects): the right half where a control is on that row,
// else the whole cell. A wrapped last line has ▼ on its last row, not
// beside the button.
func (e *Editor) expandLeft(line, up, down int, paint [2]port.Rect) float32 {
	if line == up && paint[0].Dx() > 0 || line == down && paint[1].Dx() > 0 && e.heights().Rows(line) <= 1 {
		return e.expandHalf()
	}
	return 0
}

// paintExpand paints control k (0: ▲, 1: ▼) in r, the whole of its part
// of the row (expandRects; the gutter's clip cuts what is out of view),
// hot when the pointer is on it.
func (e *Editor) paintExpand(c port.Canvas, k int, r port.Rect, hot bool) {
	fg := e.Theme.Tertiary // a named tone (the legend, theme-switch), as quiet as the line numbers
	if hot {
		inset := e.snapPx(min(r.Dx(), r.Dy()) * 0.1)
		c.Fill(port.R(r.Min.X+inset, r.Min.Y+inset, r.Max.X-inset, r.Max.Y-inset), e.Theme.Tints.Selection)
		fg = e.Theme.You
	}
	cx, cy := (r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2
	arm := min(r.Dx()*0.32, e.lineH*0.18)
	dy := arm / 2
	w := max(1.5, e.lineH*0.08)
	name := "expand:below"
	if k == 0 {
		name, dy = "expand:above", -dy
	}
	begin(c, name, fg)
	polyline(c, w, fg, port.Point{X: cx - arm, Y: cy - dy}, port.Point{X: cx, Y: cy + dy}, port.Point{X: cx + arm, Y: cy - dy})
	end(c)
}

func inRect(r port.Rect, p port.Point) bool {
	return p.X >= r.Min.X && p.X < r.Max.X && p.Y >= r.Min.Y && p.Y < r.Max.Y
}

// ExpandAt reports whether p (view coordinates) is on a control where the
// layout has it now, and which: above (▲) or below (▼). A press in the
// pane is aimed first (R84: on what the latest frame painted, moved to
// where it is now), so it finds the control of the row it was on.
func (e *Editor) ExpandAt(p port.Point) (above, ok bool) {
	if e.onBand(p) || p.X < 0 {
		return false, false
	}
	hit := e.xc.r // a new font or theme has no rows laid out till its frame: what the screen shows (R84)
	if e.lineH > 0 {
		if p.X >= e.commentW() {
			return false, false
		}
		_, _, _, hit = e.expandRects()
	}
	for k, r := range hit {
		if r.Dx() > 0 && inRect(r, p) {
			return k == 0, true
		}
	}
	return false, false
}

// ExpandHot reports whether the pointer is on a control the last frame
// painted, and which: the pane names its command then.
func (e *Editor) ExpandHot() (above, ok bool) {
	if !e.xc.ptrIn {
		return false, false
	}
	for k, r := range e.xc.r {
		if r.Dx() > 0 && inRect(r, e.xc.ptr) {
			return k == 0, true
		}
	}
	return false, false
}

// ExpandControl reports where the last frame painted the control of
// direction above, as a point on it (view coordinates): the middle of its
// part in view.
func (e *Editor) ExpandControl(above bool) (port.Point, bool) {
	r := e.xc.r[1]
	if above {
		r = e.xc.r[0]
	}
	if r.Dx() <= 0 {
		return port.Point{}, false
	}
	return port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}, true
}

// expandHover follows the pointer for the control: a frame when it comes
// onto one or leaves it.
func (e *Editor) expandHover(h port.Host, p port.Point, on bool) {
	e.xc.ptr, e.xc.ptrIn = p, on
	var hot [2]bool
	if above, ok := e.ExpandHot(); ok {
		hot[1] = !above
		hot[0] = above
	}
	if hot != e.xc.hot {
		h.Invalidate()
	}
}

// Shown reports the lines (from 0) a windowed editor shows now; ok is
// false for an editor that shows its whole text or none of it.
func (e *Editor) Shown() (first, last int, ok bool) {
	e.sync()
	if !e.windowed() || e.win.Hide {
		return 0, 0, false
	}
	return e.win.First, e.win.Last, true
}
