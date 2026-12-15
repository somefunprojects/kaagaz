package view

import (
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/rowtree"
)

// A box is room between the lines that a pane owns: a block of the row
// tree under a line, as tall as the pane says, painted by the pane (ruling
// R33: the comments of a range sit in a box below it, never in a margin).
// The text view gives it its place and nothing else: it does not know what
// is in a box.
//
// Opening or closing a box never moves a line above it: the scroll position
// is content (the first visible row), and a box is always below the line it
// belongs to. What is below the box makes room.

// Box is one box of a frame.
type Box struct {
	// Key names the box across frames.
	Key string
	// At is a byte of the snapshot the boxes were asked for: the box is
	// under the rows of the line that holds it.
	At int
	// Above puts the box above the line that holds At instead of under
	// it: under the line's owned rows above it (view.RowBlock, the removed
	// lines of a hunk), so that a box about those rows is under them.
	Above bool
	// Height is its height in logical px.
	Height float32
	// Paint draws it into r, a rectangle of the view: the full width of the
	// text area, and all of the box. vis is the text area in view; what is
	// drawn outside it is clipped.
	Paint func(c port.Canvas, s port.Shaper, r, vis port.Rect)
	// Dump, if set, returns the box as lines of text, for dumps of a view
	// (List.Dump). It is not called by a frame.
	Dump func() []string
}

type boxOpts struct {
	// Boxes, if set, is asked once a frame for every box of snap, the
	// snapshot being painted (not only those in view: a box above the view
	// has its height too). width is the width a box gets.
	Boxes func(snap *buffer.Snapshot, width float32) []Box

	boxes    []Box // of the last frame
	boxID    map[string]rowtree.BlockID
	boxDrawn []drawnBox
	// boxReveal: the box to bring into view at the next frame.
	boxReveal string
}

type drawnBox struct {
	key string
	r   port.Rect
}

// syncBoxes asks the pane for the boxes and brings the tree's blocks in
// step with them. W is the width of the view.
func (e *Editor) syncBoxes(W float32) {
	grids := e.gridBoxes()
	if e.Boxes == nil && len(e.boxID) == 0 && len(grids) == 0 {
		return
	}
	if e.tree.Err() != nil {
		return
	}
	e.boxes = e.boxes[:0]
	if e.Boxes != nil {
		e.boxes = append(e.boxes, e.Boxes(e.snap, max(0, W-e.gutterW()))...)
	}
	panes := len(e.boxes)
	e.boxes = append(e.boxes, grids...)
	if e.boxID == nil {
		e.boxID = map[string]rowtree.BlockID{}
	}
	n := e.tree.Count()
	f, l := 0, n-1
	if e.windowed() {
		f, l = e.win.First, min(e.win.Last, n-1)
	}
	want := make(map[string]bool, len(e.boxes))
	changed := false
	kept := e.boxes[:0]
	for i, b := range e.boxes {
		if n == 0 || b.Key == "" || want[b.Key] {
			continue
		}
		line := e.text.OffsetToPoint(max(0, min(b.At, e.text.Len()))).Line
		if line < f || line > l {
			continue // not a line this view shows
		}
		kept = append(kept, b)
		want[b.Key] = true
		h := float64(max(0, b.Height))
		side := rowtree.Below
		if b.Above {
			side = rowtree.Above
		}
		id, ok := e.boxID[b.Key]
		if ok {
			cur, has := e.tree.Block(id)
			switch {
			case !has:
				ok = false
			case cur.Line != line || cur.Side != side:
				if t, moved := e.tree.MoveBlock(id, line, side); moved && e.treeEdit(t) {
					changed = true
				}
			}
			if has && cur.Height != h {
				if t, did := e.tree.ResizeBlock(id, h); did && e.treeEdit(t) {
					changed = true
				}
			}
		}
		if !ok {
			if e.hiddenTo(line) >= 0 && e.treeEdit(e.tree.Unhide(line)) {
				changed = true // a box opened on a hidden line opens its fold (R116 rule 4, fold.go)
			}
			// order: under the owned rows of the line on that side
			// (window.go: 0), in the order the pane gave; a table's grid
			// under all of the pane's, whichever came first (mdtable.go)
			ord := 1 + i
			if i >= panes {
				ord += 1 << 20
			}
			t, nid := e.tree.AddBlock(line, side, ord, h)
			if e.treeEdit(t) && nid != 0 {
				e.boxID[b.Key] = nid
				changed = true
			}
		}
	}
	e.boxes = kept
	for k, id := range e.boxID {
		if !want[k] {
			if t, ok := e.tree.RemoveBlock(id); ok && e.treeEdit(t) {
				changed = true
			}
			delete(e.boxID, k)
		}
	}
	if changed {
		e.gen++
	}
}

// boxSpan is the document y range of box key, if the tree has it.
func (e *Editor) boxSpan(key string) (top, bot Units, line int, ok bool) {
	id, has := e.boxID[key]
	if !has {
		return 0, 0, 0, false
	}
	tb, has := e.tree.Block(id)
	if !has || tb.Hidden {
		return 0, 0, 0, false
	}
	top = treeUnits(tb.Top)
	return top, top + treeUnits(tb.Height), tb.Line, true
}

// paintBoxes has the pane draw the boxes that meet the viewport below a
// band band high (the sticky header, sticky.go). It runs inside the clip
// of the text layer.
func (e *Editor) paintBoxes(c port.Canvas, s port.Shaper, aTop Units, dyS, gw, W, band, H float32) {
	e.boxDrawn = e.boxDrawn[:0]
	for _, b := range e.boxes {
		t, bt, _, ok := e.boxSpan(b.Key)
		if !ok {
			continue
		}
		top := float32((t - aTop).Px()) - dyS
		bot := top + float32((bt - t).Px())
		if top >= H || bot <= 0 || band > 0 && bot <= band || bot <= top {
			continue
		}
		e.boxDrawn = append(e.boxDrawn, drawnBox{key: b.Key, r: port.R(0, top, W, bot)})
		if b.Paint != nil {
			b.Paint(c, s, port.R(gw, top, W, bot), port.R(gw, band, W, H))
		}
	}
}

// BoxAt returns the box painted at p in the last frame (a point of the
// view; the gutter beside a box counts), and where it was painted.
func (e *Editor) BoxAt(p port.Point) (key string, r port.Rect, ok bool) {
	if p.Y >= e.viewH() || e.onBand(p) {
		return "", port.Rect{}, false
	}
	for _, d := range e.boxDrawn {
		if p.X >= d.r.Min.X && p.X < d.r.Max.X && p.Y >= d.r.Min.Y && p.Y < d.r.Max.Y {
			return d.key, d.r, true
		}
	}
	return "", port.Rect{}, false
}

// BoxRect is where box key was painted in the last frame, if it was.
func (e *Editor) BoxRect(key string) (port.Rect, bool) {
	for _, d := range e.boxDrawn {
		if d.key == key {
			return d.r, true
		}
	}
	return port.Rect{}, false
}

// RevealBox brings box key into view at the next frame, scrolling as
// little as that takes and never past the line the box is under. It is for
// a box the reader is about to type in; a box that is only opened is not
// revealed, because that would move the line the reader pointed at.
func (e *Editor) RevealBox(key string) { e.boxReveal = key }

// showBox does what RevealBox asked for. It reports whether it scrolled.
func (e *Editor) showBox() bool {
	key := e.boxReveal
	if id, has := e.boxID[key]; has { // a box revealed on a hidden line opens its fold (R116 rule 4)
		if tb, has := e.tree.Block(id); has && tb.Hidden && e.treeEdit(e.tree.Unhide(tb.Line)) {
			e.gen++
		}
	}
	top, bot, line, ok := e.boxSpan(key)
	if !ok {
		return false // not in the tree yet: asked again at the next frame
	}
	e.boxReveal = ""
	if e.embedded {
		return false // the List scrolls
	}
	hs := e.heights()
	place := func(moving bool) (ny, y, res Units) {
		y, H, res := e.usableView(false, moving) // the view less the sticky header's row (sticky.go)
		ny = y
		if bot > y+H {
			ny = bot - H
		}
		// the last row of the box's line stays in view, above the box
		return min(ny, top-hs.RowHeight(line)), y, res
	}
	ny, y, res := place(false) // on screen as it is
	if ny != y && (e.wrapW > 0 || e.proseOn()) {
		// It scrolls, and wrapped rows are counted short until measured: the view's worth of rows
		// above the box is measured (as scrollBy measures the rows it goes to) and the box placed again.
		off := e.text.LineEnd(line)
		if tb, _ := e.tree.Block(e.boxID[key]); tb.Side == rowtree.Above {
			off = e.text.LineStart(line)
		}
		e.measureUp(off, ToUnits(float64(e.viewH())))
		if top, bot, line, ok = e.boxSpan(key); !ok {
			return false
		}
		hs = e.heights()
		ny, y, res = place(false)
	}
	if ny == y {
		return false
	}
	if _, _, r := e.usableView(false, true); r != res {
		ny, _, res = place(true) // it scrolls: in the view a scroll may find
	}
	e.setScrollU(ny - res)
	return true
}

// dumpBoxes is the dump lines of the boxes under line (above it, with
// above).
func (e *Editor) dumpBoxes(line int, above bool) (out []string) {
	for _, b := range e.boxes {
		if _, _, l, ok := e.boxSpan(b.Key); ok && l == line && b.Above == above && b.Dump != nil {
			for _, t := range b.Dump() {
				out = append(out, "  ┆ \t"+t)
			}
		}
	}
	return out
}

// ---------------------------------------------------------------- text in a box

// Flow is read-only text in rows no wider than the width it is given: the
// text of a box. It is a text view on a buffer of its own, so that what a
// box shows is laid out as everything else is (soft wrap, right-to-left
// runs row by row, wide characters, tabs), and by no second piece of code.
// It has no caret and takes no events.
type Flow struct {
	font  port.FontSpec
	theme Theme
	text  string
	doc   *Document
	ed    *Editor
	// the height last counted, and what it was counted for
	w, scale float32
	h        float32
	ok       bool
}

// NewFlow returns an empty flow in the face font. Of theme it uses Canvas
// for its background and Text for all of its text: a comment is prose, and
// none of it is coloured as code (Theme.Prose makes such a theme of the
// surface the flow lies on).
func NewFlow(font port.FontSpec, theme Theme) *Flow {
	return &Flow{font: font, theme: theme.Prose(theme.Canvas)}
}

// SetTheme changes the face and the colours of the flow; its height is
// counted anew.
func (f *Flow) SetTheme(font port.FontSpec, theme Theme) {
	f.font, f.theme = font, theme.Prose(theme.Canvas)
	f.ok = false
	if f.ed != nil {
		f.ed.setTheme(f.theme, f.font)
	}
}

// Text is the text the flow shows.
func (f *Flow) Text() string { return f.text }

// SetText makes text the flow's text. The caller escapes it: a flow shows
// what it is given (internal/display).
func (f *Flow) SetText(text string) {
	if f.ed != nil && text == f.text {
		return
	}
	f.Close()
	f.text = text
	f.doc = NewDocument(text, buffer.Options{})
	f.ed = NewEditor(f.doc, f.font)
	f.ed.NoStatus, f.ed.NoGutter, f.ed.Wrap, f.ed.WrapIndent = true, true, true, -1
	f.ed.embedded, f.ed.noMarker = true, true
	f.ed.setTheme(f.theme, f.font)
	f.ed.cache = NewShapeCache()
	f.ok = false
}

// Close lets go of the flow's buffer.
func (f *Flow) Close() {
	if f.ed != nil {
		f.ed.Close()
		f.doc.Close()
		f.ed, f.doc = nil, nil
	}
}

// Height is the height of the flow's rows at width, in logical px. Every
// row is laid out for it, once per text, width and scale.
func (f *Flow) Height(s port.Shaper, scale, width float32) float32 {
	if f.ed == nil || s == nil {
		return 0
	}
	if f.ok && f.w == width && f.scale == scale {
		return f.h
	}
	e := f.ed
	e.sync()
	if e.scale != scale {
		e.scale = scale
		e.reshape()
		e.cache = NewShapeCache()
	}
	e.shaper, e.size = s, port.Point{X: width, Y: 0}
	e.ensureMetrics(s)
	e.syncWrap(width)
	if e.tree.Err() != nil {
		return 0
	}
	for range 4 { // counting the rows of a line can move the rows below it
		g := e.gen
		e.measureDown(0, 0, e.heights().Total()+e.rowU())
		if e.gen == g {
			break
		}
	}
	f.w, f.scale, f.ok = width, scale, true
	f.h = float32(e.embedHeight().Px())
	return f.h
}

// Paint draws the flow with its top left corner at (r.Min.X, r.Min.Y), r
// being as wide as the width its height was asked for, and as tall. Only
// the rows between the view's y0 and y1 are drawn (the part of r in view).
func (f *Flow) Paint(h port.Host, now time.Time, c port.Canvas, s port.Shaper, r port.Rect, y0, y1 float32) {
	if f.ed == nil || r.Dx() <= 0 {
		return
	}
	scale := f.scale
	if scale == 0 {
		scale = 1
	}
	f.Height(s, scale, r.Dx())
	vt := max(r.Min.Y, y0)
	vh := min(r.Max.Y, y1) - vt
	if vh <= 0 {
		return
	}
	e := f.ed
	want := ToUnits(float64(vt - r.Min.Y))
	e.setInner(want)
	// what the scroll could not take (its end keeps the last row whole: a
	// box whose last row is half under a band) the transform does: no row
	// is painted lower than it is
	lag := max(0, float32((want - e.innerY()).Px()))
	c.PushTransform(port.Translate(r.Min.X, vt-lag))
	c.PushClip(port.R(0, lag, r.Dx(), lag+vh))
	e.Frame(listHost{h}, port.FrameInfo{Now: now, Size: port.Point{X: r.Dx(), Y: vh + lag}, Scale: scale}, c, s)
	c.Pop()
	c.Pop()
	e.cache.EndFrame()
}

// OffsetAt is the byte of the flow's text nearest to p, a point from the
// top left corner Paint was given (r.Min), as the rows were last laid out:
// where a caret put at p goes. -1 before the flow is laid out.
func (f *Flow) OffsetAt(p port.Point) int {
	if f.ed == nil || !f.ok {
		return -1
	}
	e := f.ed
	top, _ := e.winSpan()
	line, row := e.heights().RowAt(top + ToUnits(float64(max(0, p.Y))))
	off, _ := e.offAtRowX(line, row, float64(p.X-e.textLeft()))
	return off
}

// Rows is the flow's rows as they were last laid out, as text: what a
// reader of the box sees line by line (for dumps and tests).
func (f *Flow) Rows() []string {
	if f.ed == nil {
		return nil
	}
	e := f.ed
	e.sync()
	var out []string
	for i, n := 0, e.text.LineCount(); i < n; i++ {
		l := e.ln(i)
		if !l.wrapped() || l.long != nil {
			out = append(out, e.line(i))
			continue
		}
		for r := 0; r < l.rows(); r++ {
			rr := l.row(r)
			out = append(out, e.line(i)[rr.c0():rr.c1()])
		}
	}
	return out
}
