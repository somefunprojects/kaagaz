package view

import (
	"math"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/text/buffer"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// The file pane's scrollbar (note 14 §4, step 5): a lane Space.Lane wide
// at the pane's right edge, over the text (code runs to the pane's edge,
// §7.1), shown whenever the text is taller than the view; the thumb is
// faint and still (R66: no motion, so it never fades out). Ticks at the
// lane's right say where things are in the whole file, from what the
// editor already asks for every frame: the comments' gutter marks (each
// in its mark's colour; the agent's square mark gives a flat tick) and
// the main caret.

// Tick roles, as text frames name them ("tick-caret:square").
const (
	TickCaret   = "caret"
	TickComment = "comment"
	TickChange  = decor.TickChange // a span's (decor.Span.Tick): a changed line
	TickFind    = decor.TickFind   // a find match or a search hit
)

// tickColor is the colour of a span's tick role (decor.Span.Tick): quiet
// roles of the theme, each its own.
func (th *Theme) tickColor(role string) (port.Color, bool) {
	switch role {
	case TickChange:
		return th.Added, true
	case TickFind:
		return th.FindTickColor(), true
	}
	return 0, false
}

// TickAt is a place in the text to tick: Y px from the text's top.
type TickAt struct {
	Y     float64
	Role  string
	Color port.Color
	Flat  bool // the agent's: wide and flat
}

// Tick is a tick laid out in the lane: Y px from the lane's top.
type Tick struct {
	Y float32
	TickAt
}

// ScrollLayout is the lane of one frame.
type ScrollLayout struct {
	Thumb    bool    // false: all of the text is in view, and the lane is empty
	From, To float32 // the thumb's top and bottom, px from the lane's top
	Len      float32 // the thumb's length before rounding (To-From is rounded)
	Ticks    []Tick  // one per role, colour, shape and px row, in the order given
}

// LayoutScroll lays out a lane laneH high for a text total px tall of
// which [top, top+view) is in view; it is empty when all of the text is in
// view. The thumb is at least minThumb long; a
// tick is tickH high and lies wholly in the lane, at its place's share of
// the text (the view may run past the text's end: the text then counts
// to the view's bottom).
func LayoutScroll(laneH, minThumb, tickH float32, top, view, total float64, at []TickAt) ScrollLayout {
	var l ScrollLayout
	span := max(total, top+view)
	if laneH <= 0 || span <= 0 {
		return l
	}
	if view >= span-0.5 {
		return l // all of the text is in view: the lane would repeat it
	}
	n := max(float64(min(minThumb, laneH)), view/span*float64(laneH))
	y := top / (span - view) * (float64(laneH) - n)
	l.Thumb, l.From, l.To, l.Len = true, float32(math.Round(y)), float32(math.Round(y+n)), float32(n)
	type key struct {
		y    float32
		role string
		c    port.Color
		flat bool
	}
	seen := map[key]bool{}
	for _, a := range at {
		y := min(max(0, float32(math.Floor(a.Y/span*float64(laneH)))), max(0, laneH-tickH))
		if k := (key{y, a.Role, a.Color, a.Flat}); !seen[k] {
			seen[k] = true
			l.Ticks = append(l.Ticks, Tick{y, a})
		}
	}
	return l
}

// scrollTicks are the places to tick in the file of a layout hs, in the
// view's lane: the spans the pane gives a tick role (changed lines, find
// matches), its comments' marks, then the main caret (drawn last, on top).
func (e *Editor) scrollTicks(hs Heights) []TickAt {
	var at []TickAt
	if e.Decor != nil || e.LaneSpans != nil {
		at = append(at, e.spanTicksCached(hs)...)
	}
	if e.Marks != nil {
		// the bytes on the rows in view: laid out, so their rows are exact
		y, x := e.scrollYU(), e.scrollX+float64(e.size.X)
		l0, r0 := hs.RowAt(y)
		l1, r1 := hs.RowAt(y + ToUnits(float64(e.viewH())) - 1)
		v0, _ := e.offAtRowX(l0, r0, e.scrollX)
		v1, _ := e.offAtRowX(l1, r1, x)
		for _, m := range e.Marks(e.snap, 0, e.text.Len()) {
			if m.Block != 0 {
				continue
			}
			at = append(at, TickAt{Y: e.rowTopOf(hs, m.From, m.From >= v0 && m.From <= v1).Px(), Role: TickComment, Color: m.Color, Flat: m.Shape == decor.MarkSquare})
		}
	}
	return append(at, TickAt{Y: e.rowTopOf(hs, e.sel.Main().Head, true).Px(), Role: TickCaret, Color: e.Theme.CaretColor()})
}

// spanTickCache is the span ticks as last worked out, and what they were
// worked out from: the text's revision, its height and the lane's, and the
// pane's LaneKey. Asking Decor for the whole text costs in proportion to
// its spans (10,000 find matches, merged with the comments' ranges); a
// frame that changed none of these reuses the ticks, already one per lane
// px row per role.
type spanTickCache struct {
	ok           bool
	rev          buffer.Rev
	total, laneH float64
	key          any
	ticks        []TickAt
}

// spanTicksCached is spanTicks of the whole text's Decor, worked out again
// only when the cache's key moved. With no LaneKey every frame asks.
func (e *Editor) spanTicksCached(hs Heights) []TickAt {
	c := &e.laneCache
	var key any
	if e.LaneKey != nil {
		key = e.LaneKey()
	}
	total, laneH := hs.Total().Px(), float64(e.viewH())
	if e.LaneKey != nil && c.ok && c.rev == e.snap.Rev() && c.total == total && c.laneH == laneH && c.key == key {
		return c.ticks
	}
	c.ok, c.rev, c.total, c.laneH, c.key = true, e.snap.Rev(), total, laneH, key
	var spans []decor.Span
	if e.LaneSpans != nil {
		spans = e.LaneSpans(e.snap)
	} else {
		spans = e.Decor(e.snap, 0, e.text.Len())
	}
	c.ticks = e.spanTicks(hs, e.viewH(), spans, c.ticks[:0])
	return c.ticks
}

// spanTicks adds the ticks of the spans with a tick role. A role ticks a
// lane px row once, so once a span is ticked, the spans of that role
// before the first line of the next px row are passed over without being
// placed: ten thousand find matches cost a lookup per px row of the lane,
// not one per match.
func (e *Editor) spanTicks(hs Heights, laneH float32, spans []decor.Span, at []TickAt) []TickAt {
	if len(spans) == 0 || laneH <= 0 {
		return at
	}
	// in order within each role, as LaneSpans gives them; else a sorted copy
	ts := spans
	if !sortedPerRole(spans) {
		ts = slices.Clone(spans)
		slices.SortStableFunc(ts, func(a, b decor.Span) int { return a.From - b.From })
	}
	span := hs.Total().Px()
	// per role: offsets below next are on a px row ticked (a few roles: a
	// slice, no map, as this runs once per span)
	type roleAt struct {
		role string
		next int
		col  port.Color
		ok   bool
	}
	var roles []roleAt
	n := e.text.Len()
	for _, d := range ts {
		if d.Tick == "" {
			continue
		}
		ri := -1
		for i := range roles {
			if roles[i].role == d.Tick {
				ri = i
				break
			}
		}
		if ri < 0 {
			col, ok := e.Theme.tickColor(d.Tick)
			roles = append(roles, roleAt{role: d.Tick, col: col, ok: ok})
			ri = len(roles) - 1
		}
		r := &roles[ri]
		if !r.ok || d.From < r.next || d.From > n {
			continue
		}
		col := r.col
		y := e.rowTopOf(hs, d.From, false).Px()
		at = append(at, TickAt{Y: y, Role: d.Tick, Color: col})
		if span <= 0 {
			continue
		}
		// the first line that starts at or below the next px row
		row := math.Floor(y/span*float64(laneH)) + 1
		line := hs.LineAt(ToUnits(row * span / float64(laneH)))
		if hs.Top(line) < ToUnits(row*span/float64(laneH)) {
			line++
		}
		if line >= e.text.LineCount() {
			r.next = n + 1
		} else {
			r.next = max(d.From+1, e.text.LineStart(line))
		}
	}
	return at
}

// sortedPerRole reports whether the spans of each tick role are in order of
// From (the passing over in spanTicks needs no more).
func sortedPerRole(spans []decor.Span) bool {
	type last struct {
		role string
		from int
	}
	var ls []last // a few roles
	for _, d := range spans {
		if d.Tick == "" {
			continue
		}
		i := -1
		for k := range ls {
			if ls[k].role == d.Tick {
				i = k
				break
			}
		}
		if i < 0 {
			ls = append(ls, last{d.Tick, d.From})
			continue
		}
		if d.From < ls[i].from {
			return false
		}
		ls[i].from = d.From
	}
	return true
}

// rowTopOf is the top of the visual row of off: of a soft-wrapped line,
// the row of off, not the line's first row. exact (the main caret, whose
// row settle has laid out, or a byte on a row in view) asks the line's
// layout; otherwise nothing is laid out while painting, and the row is off's share of the line's bytes
// over the rows the layout counts for it.
func (e *Editor) rowTopOf(hs Heights, off int, exact bool) Units {
	line := e.lineOf(off)
	if n := hs.Rows(line); n <= 1 {
		return hs.Top(line)
	} else if !exact {
		ls, end := e.text.LineStart(line), e.text.LineEnd(line)
		return hs.RowTop(line, min(n-1, n*(off-ls)/max(1, end-ls)))
	}
	line, row, _ := e.caretPos(off)
	return hs.RowTop(line, row)
}

// paintScroll draws the lane at the right edge x1 of a view H high whose
// top is top px down a text of the layout hs.
func (e *Editor) paintScroll(c port.Canvas, hs Heights, x1, H float32, top float64) {
	total := hs.Total().Px()
	if float64(H) >= max(total, top+float64(H))-0.5 {
		e.grip.painted(ScrollLayout{}, H, float64(H), total)
		return // all in view: an empty lane, and no need to ask for the ticks
	}
	paintLane(c, &e.Theme, &e.grip, x1, H, top, total, e.scrollTicks(hs))
}

// paintLane lays out and paints a lane at the right edge x1 of a view H
// high showing [top, top+H) of a text total px tall, and records what it
// painted in g: a press is judged against the lane as painted.
func paintLane(c port.Canvas, th *Theme, g *scrollGrip, x1, H float32, top, total float64, at []TickAt) {
	sp := &th.Space
	for i := range at {
		if col, ok := th.tickColor(at[i].Role); ok {
			at[i].Color = col // the theme's now, before ticks of one colour are merged: kept ticks follow a new look
		}
	}
	l := LayoutScroll(H, minThumb(th), sp.Lane/4, top, float64(H), total, at)
	g.painted(l, H, float64(H), total)
	if l.Thumb {
		ScrollThumb(c, th, x1, 0, H, l.From/H, l.To/H, g.on || g.near)
	}
	for _, t := range l.Ticks {
		ScrollTick(c, th, x1, t.Y, t.Color, t.Flat, t.Role)
	}
}

// ---------------------------------------------------------------- grabbing the lane

// laneZone is how far in from a view's right edge the pointer is the
// scrollbar's: the lane and a grip of Unit beside it (16 px at 12).
func laneZone(th *Theme) float32 { return th.Space.Lane + th.Space.Unit }

// minThumb is the thumb's least length: twice the lane's width, so that a
// thumb of a text of millions of rows can still be grabbed (24 px at 12).
func minThumb(th *Theme) float32 { return 2 * th.Space.Lane }

// scrollGrip is the pointer's hold on one view's scrollbar. A primary press
// in the lane's zone (laneZone) is the scrollbar's and nothing else's: it
// grabs the thumb where it was pressed, or, off the thumb, centres the thumb
// on the press first; until the release (or a cancel: CancelPress, focus
// lost, the view closed) every drag puts the thumb's grabbed point under
// the pointer, wherever the pointer is. A drag that began in the lane
// never selects. near is the pointer being in the zone (hover): the thumb
// shows active then, as it does while held.
type scrollGrip struct {
	on     bool    // a drag that began in the lane
	grab   float32 // where the thumb is held, px below its top
	y      float32 // the pointer's y in the lane, at the last press or drag
	aim    float64 // the text's height the last scroll from y was worked out by
	reaim  bool    // the height changed under the drag: scroll from y again
	reaims int     // consecutive reaim frames since last pointer move (capped at 2)
	near   bool    // the pointer is in the zone

	// the lane as last painted
	shown       bool
	laneH, from float32
	n           float32 // the thumb's length, unrounded
	view, total float64
}

// Rows laid out since the last scroll (estimates made exact) change the
// text's height under a held thumb, which then is no longer under the
// pointer: reaim asks the next frame to scroll from the pointer again by
// the height as it is now, capped to 2 reaim frames so variable-height lines
// settle without oscillating.
func (g *scrollGrip) painted(l ScrollLayout, laneH float32, view, total float64) {
	g.shown, g.laneH, g.from, g.n, g.view, g.total = l.Thumb, laneH, l.From, l.Len, view, total
	if !l.Thumb {
		g.on = false // nothing to hold: the text fits now
		g.reaims = 0
	}
	g.reaim = g.on && g.reaims < 2 && math.Abs(total-g.aim) > 0.5
}

// in says whether p (view coordinates) is in the zone of a view W wide
// whose lane is laneH high.
func (g *scrollGrip) in(th *Theme, W float32, p port.Point) bool {
	return p.X >= W-laneZone(th) && p.Y >= 0 && p.Y < g.laneH
}

// press begins a drag at lane y; false if no thumb was painted.
func (g *scrollGrip) press(y float32) bool {
	if !g.shown {
		return false
	}
	g.on, g.y, g.reaims = true, y, 0
	if y >= g.from && y < g.from+g.n {
		g.grab = y - g.from
	} else {
		g.grab = g.n / 2 // the thumb centres on the press
	}
	return true
}

// topAt is the text's top, px, that puts the held point of the thumb at
// lane y: the inverse of LayoutScroll's thumb placement.
func (g *scrollGrip) topAt(y float32) float64 {
	g.y, g.aim, g.reaim = y, g.total, false
	room := float64(g.laneH - g.n)
	if room <= 0 {
		return 0
	}
	f := min(1, max(0, float64(y-g.grab)/room))
	return f * max(0, g.total-g.view)
}

// setNear records whether the pointer is in the zone; it reports a change.
func (g *scrollGrip) setNear(near bool) bool {
	if g.near == near {
		return false
	}
	g.near = near
	return true
}

// ---------------------------------------------------------------- the file view's lane

// hasLane: the editor paints a lane (the file pane's, scrollbar.go), so
// its zone is the lane's, painted with a thumb or not.
// noLane (tests of clicks at the text's right end) leaves the zone to the
// text.
func (e *Editor) hasLane() bool { return !e.embedded && !e.NoGutter && !e.noLane && e.shaper != nil }

// TextSpan is the text area's horizontal extent in view coordinates, as the
// latest layout sized it: from the gutter's right edge to the view's right
// edge, short of the scrollbar's zone when the editor has a lane. A box
// painted over the text (the hover's) stays inside it.
func (e *Editor) TextSpan() (left, right float32) {
	right = e.size.X
	if e.hasLane() {
		right -= laneZone(&e.Theme)
	}
	return e.gutterW(), right
}

// InLane reports whether a press at p (view coordinates) is the
// scrollbar's: within laneZone of the right edge, above the status strip.
// Such a press never reaches the text (a pane routes it here first).
func (e *Editor) InLane(p port.Point) bool {
	if !e.hasLane() || p.X < e.size.X-laneZone(&e.Theme) || p.Y < 0 || p.Y >= e.viewH() {
		return false
	}
	if e.onBand(p) {
		return false // the sticky header is painted over the lane's place: the band's (sticky.go)
	}
	key, _, box := e.BoxAt(p) // a box is painted over the lane's place: a press on it is the box's
	// a markdown grid and the dim line under a table end short of the lane (mdtable.go)
	return !box || strings.HasPrefix(key, "mdgrid:") || strings.HasPrefix(key, "mdnote:")
}

// lanePointer handles the pointer while it is the lane's: a press in the
// zone, and the drag and release after one. It reports whether ev was the
// lane's.
func (e *Editor) lanePointer(h port.Host, ev port.PointerEvent) bool {
	switch ev.Kind {
	case port.PointerPress:
		if !e.InLane(ev.Pos) {
			return false
		}
		if ev.Button == port.ButtonPrimary && e.grip.press(ev.Pos.Y) {
			e.ScrolledVertically() // his scroll: a pending jump does not take the view back (tf-reveal)
			e.laneTo(ev.Pos.Y)
		}
		h.Invalidate()
		return true // a press in the zone is nobody else's, with a thumb or not
	case port.PointerDrag:
		if !e.grip.on {
			return false
		}
		e.grip.reaims = 0
		e.ScrolledVertically()
		e.laneTo(ev.Pos.Y)
		h.Invalidate()
		return true
	case port.PointerRelease:
		if !e.grip.on {
			return false
		}
		e.grip.on, e.grip.reaims = false, 0
		e.grip.near = e.InLane(ev.Pos)
		h.Invalidate()
		return true
	}
	return false
}

// laneTo scrolls so the held point of the thumb is at lane y.
func (e *Editor) laneTo(y float32) {
	e.setScrollU(ToUnits(e.grip.topAt(y)))
}
