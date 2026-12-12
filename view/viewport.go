package view

import "math"

// Units is a vertical distance, or a document y, in 1/64 of a logical
// pixel: the grid on which the row tree (view/rowtree) keeps every height.
// All vertical layout in the view is integer arithmetic in Units; pixels as
// floating point appear only where a scroll delta or a pointer position
// comes in (ToUnits, rounded once) and where a distance from the scroll
// anchor, which is screen-sized, goes out to the painter (Px).
type Units int64

// UnitsPerPx is the number of Units in one logical pixel.
const UnitsPerPx = 64

const maxUnits = Units(1) << 60

// ToUnits converts logical pixels, rounding to the nearest unit. Values
// beyond the range (a "scroll to the end" delta of 1e30) stop at its ends,
// and NaN is 0.
func ToUnits(px float64) Units {
	v := math.Round(px * UnitsPerPx)
	switch {
	case v != v:
		return 0
	case v >= float64(maxUnits):
		return maxUnits
	case v <= -float64(maxUnits):
		return -maxUnits
	}
	return Units(v)
}

// Px converts to logical pixels. It is exact up to 2^53 units.
func (u Units) Px() float64 { return float64(u) / UnitsPerPx }

// Heights answers vertical layout questions about the lines of one text and
// the visual rows each of them takes (one unless soft wrap gave it more).
// The editor asks one implementation, the row tree behind treeHeights;
// Uniform is the test double.
//
// Every y and height is in Units, so no answer depends on the order of
// additions and Top, RowTop and RowAt agree exactly, however tall the
// document is.
type Heights interface {
	Count() int
	Top(line int) Units    // y of the top of line's first row
	Height(line int) Units // height of all its rows
	LineAt(y Units) int    // line containing y, clamped to [0, Count)
	Total() Units

	Rows(line int) int             // visual rows of line, at least 1 for a line that shows
	RowHeight(line int) Units      // height of each of them
	RowTop(line, row int) Units    // Top(line) + row*RowHeight(line)
	RowAt(y Units) (line, row int) // the row containing y, clamped to the rows there are
}

// Uniform is one row per line at a fixed height.
type Uniform struct {
	N int
	H Units
}

func (u Uniform) Count() int               { return u.N }
func (u Uniform) Top(line int) Units       { return Units(line) * u.H }
func (u Uniform) Height(line int) Units    { return u.H }
func (u Uniform) Total() Units             { return Units(u.N) * u.H }
func (u Uniform) Rows(line int) int        { return 1 }
func (u Uniform) RowHeight(line int) Units { return u.H }
func (u Uniform) RowTop(line, _ int) Units { return u.Top(line) }
func (u Uniform) RowAt(y Units) (int, int) { return u.LineAt(y), 0 }
func (u Uniform) LineAt(y Units) int {
	if u.N == 0 || u.H <= 0 || y < 0 {
		return 0
	}
	return int(min(Units(u.N-1), y/u.H))
}

// MaxScroll lets the last row scroll up to the top of the viewport
// (scroll-past-end), and no further.
func MaxScroll(h Heights) Units {
	n := h.Count()
	if n == 0 {
		return 0
	}
	last := n - 1
	if h.Height(last) == 0 && h.Total() > 0 { // the last line has no rows (under a fold): the last one shown
		last = h.LineAt(h.Total() - 1)
	}
	return max(0, h.RowTop(last, max(0, h.Rows(last)-1)))
}

func ClampScroll(h Heights, y Units) Units {
	return max(0, min(y, MaxScroll(h)))
}

// VisibleRange returns [first, last] lines intersecting [y, y+viewH) widened
// by overscan on both sides.
func VisibleRange(h Heights, y, viewH, overscan Units) (first, last int) {
	if h.Count() == 0 {
		return 0, -1
	}
	return h.LineAt(y - overscan), h.LineAt(y + viewH + overscan)
}

// Reveal returns a scroll offset that brings line fully into view with
// margin of context, changing scroll as little as possible.
func Reveal(h Heights, y, viewH Units, line int, margin Units) Units {
	top := h.Top(line)
	return RevealSpan(h, y, viewH, top, top+h.Height(line), margin)
}

// RevealSpan is Reveal for any span [top, bot) of the document: one row of
// a wrapped line, for the caret.
func RevealSpan(h Heights, y, viewH, top, bot, margin Units) Units {
	margin = min(margin, max(0, (viewH-(bot-top))/2))
	if top-margin < y {
		return ClampScroll(h, top-margin)
	}
	if bot+margin > y+viewH {
		return ClampScroll(h, bot+margin-viewH)
	}
	return y
}

// JumpScroll is the one rule of a jump (view/DECISIONS.md "One reveal rule
// for every jump"): the scroll offset after the caret jumps to the span
// [top, bot) of the document, the rows of the place jumped to. Wholly in
// view: y, nothing scrolls. Otherwise, a row cut by an edge included: the
// span's middle at the view's middle (its top at the view's top when it is
// taller than the view), clamped to the document.
func JumpScroll(h Heights, y, viewH, top, bot Units) Units {
	if top >= y && bot <= y+viewH {
		return y
	}
	return ClampScroll(h, JumpTop(viewH, top, bot))
}

// JumpClip is the span a jump shows: the range's rows [top, bot) when they
// fit in the view; when taller, the caret's row [ht, hb) alone, which the
// rule then centres like any target. After a jump the caret is on screen,
// so the next key does not throw the view to it.
func JumpClip(viewH, top, bot, ht, hb Units) (Units, Units) {
	if bot-top <= viewH {
		return top, bot
	}
	return ht, hb
}

// JumpTop is where JumpScroll puts the view's top for a span not in view,
// before clamping.
func JumpTop(viewH, top, bot Units) Units {
	if span := bot - top; span < viewH {
		return top - (viewH-span)/2
	}
	return top
}
