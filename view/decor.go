package view

import (
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// paneOpts is what a pane (package ui) sets on an editor from outside. None
// of it is a place in the text: decorations are asked for anew every frame,
// for the snapshot that frame paints.
type paneOpts struct {
	// Decor, if set, is asked once a frame for the decorations that meet
	// the bytes [from, to) of snap, the snapshot being painted. The spans
	// it returns are in that snapshot's offsets and are dropped when the
	// frame ends.
	Decor func(snap *buffer.Snapshot, from, to int) []decor.Span
	// LaneSpans, if set, gives the spans with a tick role of the whole of
	// snap for the scrollbar's lane, in place of asking Decor for the whole
	// text: the same marks, without what only painting needs (a find
	// match cut where comments' ranges meet it). Sorted by From is best.
	LaneSpans func(snap *buffer.Snapshot) []decor.Span
	// LaneKey, if set, names everything besides the text that Decor's spans
	// with a tick role depend on (a find, the comments, a review): the
	// scrollbar's ticks of them are worked out again only when it, the
	// revision or a height changes. Unset, they are asked every frame.
	// What it returns must be comparable.
	LaneKey func() any
	// NoStatus leaves out the status strip: the pane has its own.
	NoStatus bool
	// NoStats leaves the frame statistics out of the status strip.
	NoStats bool
	// NoGutter leaves out the line numbers (a comment box, a review
	// document). Bars are then painted at the left edge of the text area.
	NoGutter bool
	// PlainEnter: enter only keeps the line's indentation, with no extra
	// level after a bracket (a comment box: prose, not code).
	PlainEnter bool
	// MaxLen, if set, is the longest text the person's own edits (typing,
	// paste, an input method) may make: an edit that would leave the text
	// longer than MaxLen and longer than it is is refused whole (never cut,
	// so never inside a character), and TooLong is told by how many bytes
	// it would be over. Shortening a text already over it is allowed.
	MaxLen  int
	TooLong func(over int)

	chgHits []chgHit      // clickable change bars and removed-line triangles painted in the last frame
	triBuf  [3]port.Point // scratch for Triangle, so a frame of closed marks allocates nothing
}

type chgHit struct {
	key uint64
	r   port.Rect
	tri bool
}

func (e *Editor) statusHeight() float32 {
	if e.NoStatus {
		return 0
	}
	return e.Theme.Space.StatusStrip
}

// decorations asks the pane for this frame's decorations of the lines in
// view.
func (e *Editor) decorations(lrs []lineRef) []decor.Span {
	if len(lrs) == 0 || e.Decor == nil {
		return nil
	}
	// Each run of lines without a fold between is asked on its own, so a
	// fold's hidden lines cost nothing (fold.go). A span that meets an
	// earlier run was given with it: it is not taken twice.
	var out []decor.Span
	for k := 0; k < len(lrs); {
		j := k + 1
		for j < len(lrs) && lrs[j].i == lrs[j-1].i+1 {
			j++
		}
		run := e.Decor(e.snap, lrs[k].ls, lrs[j-1].ls+lrs[j-1].n)
		if k == 0 && j == len(lrs) {
			return run
		}
		for _, d := range run {
			if k == 0 || d.From > lrs[k-1].ls+lrs[k-1].n {
				out = append(out, d)
			}
		}
		k = j
	}
	return out
}

// meets reports whether a span decorates the line [ls, le]: it holds one of
// its bytes (its terminator counts), or is an empty span on it.
func meets(d decor.Span, ls, le int) bool {
	if d.From == d.To {
		return d.From >= ls && d.From <= le
	}
	return d.From <= le && d.To > ls
}

// decorLine paints the line backgrounds of one row of the line [ls, le].
func (e *Editor) decorLine(c port.Canvas, decs []decor.Span, ls, le int, gw, w, top, rowH float32) {
	for _, d := range decs {
		if d.LineBg != 0 && meets(d, ls, le) {
			c.Fill(port.R(gw, top, w, top+rowH), d.LineBg)
		}
		if e.NoGutter && d.Bar != 0 && meets(d, ls, le) {
			c.Fill(port.R(0, top, e.Theme.Space.Bar, top+rowH), d.Bar)
		}
	}
}

// decorText paints range backgrounds behind the part [ps, pe) of a row that
// ll lays out; lb is the offset of ll's column 0 and ox its x.
func (e *Editor) decorText(c port.Canvas, decs []decor.Span, ll *LineLayout, ox float32, lb, ps, pe int, top, rowH float32) {
	for _, d := range decs {
		if d.Bg == 0 || d.To <= ps || d.From >= pe || d.From >= d.To {
			continue
		}
		e.spans = ll.SelSpans(max(d.From, ps)-lb, min(d.To, pe)-lb, e.spans[:0])
		for _, sp := range e.spans {
			c.Fill(port.R(ox+sp[0], top, ox+sp[1], top+rowH), d.Bg)
		}
	}
}

// decorUnderline paints range underlines beneath the part [ps, pe) of a row
// that ll lays out; lb is the offset of ll's column 0 and ox its x.
func (e *Editor) decorUnderline(c port.Canvas, decs []decor.Span, ll *LineLayout, ox float32, lb, ps, pe int, top, base, rowH float32) {
	uH := e.Theme.Space.Divider
	if uH <= 0 {
		uH = 1
	}
	uTop := min(base+2, top+rowH-uH)
	for _, d := range decs {
		if d.Underline == 0 || d.To <= ps || d.From >= pe || d.From >= d.To {
			continue
		}
		e.spans = ll.SelSpans(max(d.From, ps)-lb, min(d.To, pe)-lb, e.spans[:0])
		for _, sp := range e.spans {
			c.Fill(port.R(ox+sp[0], uTop, ox+sp[1], uTop+uH), d.Underline)
		}
	}
}

// markerRight is the right edge of the gutter's marker column (between the
// line numbers and the fold column, or the gutter's right edge when there is
// no fold column).
func (e *Editor) markerRight(gw float32) float32 {
	if e.foldColW() > 0 {
		return min(gw, e.foldColX())
	}
	return gw
}

// changeTriX is the horizontal centre of a removed-lines triangle in the
// gutter's marker column.
func (e *Editor) changeTriX(gw float32) float32 {
	x0 := e.numRight()
	x1 := min(e.markerRight(gw), x0+max(e.Theme.Space.MarkerCol, e.Theme.Space.Bar+2*e.Theme.Space.Unit))
	return e.snapPx((x0 + x1) / 2)
}

func (e *Editor) recordChgHit(key uint64, r port.Rect, tri bool) {
	if key == 0 || r.Dx() <= 0 || r.Dy() <= 0 {
		return
	}
	if !tri && len(e.chgHits) > 0 {
		last := &e.chgHits[len(e.chgHits)-1]
		if !last.tri && last.key == key && last.r.Min.X == r.Min.X && last.r.Max.X == r.Max.X && r.Min.Y <= last.r.Max.Y+1 && r.Max.Y >= last.r.Min.Y-1 {
			last.r.Min.Y = min(last.r.Min.Y, r.Min.Y)
			last.r.Max.Y = max(last.r.Max.Y, r.Max.Y)
			return
		}
	}
	e.chgHits = append(e.chgHits, chgHit{key: key, r: r, tri: tri})
}

func (e *Editor) recordTriHit(key uint64, gw, cy, bandH, H float32) {
	if key == 0 {
		return
	}
	hitH := max(e.Theme.Space.Lane, e.lineH*0.7)
	x0, x1 := e.numRight(), e.markerRight(gw)
	hr := port.R(x0, max(bandH, cy-hitH/2), x1, min(H, cy+hitH/2))
	e.recordChgHit(key, hr, true)
}

// ChangeHitAt returns the clickable change mark (removed-lines triangle or
// replaced range's bar) painted at p in the last frame, and its hit rect.
func (e *Editor) ChangeHitAt(p port.Point) (key uint64, r port.Rect, ok bool) {
	if e.NoGutter || p.X < 0 || p.Y < 0 || p.Y >= e.viewH() || e.onBand(p) {
		return 0, port.Rect{}, false
	}
	for _, h := range e.chgHits {
		if h.tri && p.X >= h.r.Min.X && p.X < h.r.Max.X && p.Y >= h.r.Min.Y && p.Y < h.r.Max.Y {
			return h.key, h.r, true
		}
	}
	for _, h := range e.chgHits {
		if !h.tri && p.X >= h.r.Min.X && p.X < h.r.Max.X && p.Y >= h.r.Min.Y && p.Y < h.r.Max.Y {
			return h.key, h.r, true
		}
	}
	return 0, port.Rect{}, false
}

// ChangeHitPoint returns the centre of the clickable change mark key painted
// in the last frame, if any.
func (e *Editor) ChangeHitPoint(key uint64) (port.Point, bool) {
	if key == 0 {
		return port.Point{}, false
	}
	for _, h := range e.chgHits {
		if h.tri && h.key == key {
			return port.Point{X: (h.r.Min.X + h.r.Max.X) / 2, Y: (h.r.Min.Y + h.r.Max.Y) / 2}, true
		}
	}
	for _, h := range e.chgHits {
		if h.key == key {
			return port.Point{X: (h.r.Min.X + h.r.Max.X) / 2, Y: (h.r.Min.Y + h.r.Max.Y) / 2}, true
		}
	}
	return port.Point{}, false
}

// changeBarX is the left edge of a line's change bar: in the marker column,
// just right of the number (an added line's, a removed row's).
func (e *Editor) changeBarX(gw float32) float32 {
	return min(e.numRight()+e.Theme.Space.Unit/2, gw-e.Theme.Space.Bar)
}

// decorBar paints the gutter bars beside line [ls, le], over the rows
// from top to bot, and the removed-lines triangles on its edges (decor.Span.Dot).
func (e *Editor) decorBar(c port.Canvas, decs []decor.Span, line, ls, le int, gw, top, bot, bandH, H float32, hasTop, hasBot bool) {
	x := e.changeBarX(gw)
	x0, x1 := e.numRight(), e.markerRight(gw)
	for _, d := range decs {
		if d.Bar != 0 && meets(d, ls, le) {
			c.Fill(port.R(x, top, x+e.Theme.Space.Bar, bot), d.Bar)
			if d.BarKey != 0 {
				e.recordChgHit(d.BarKey, port.R(x0, max(bandH, top), x1, min(H, bot)), false)
			}
		}
	}
	sz := triangleSize(&e.Theme)
	for _, d := range decs { // over the bars: a triangle between lines shows
		if d.Dot != 0 && !d.DotOpen && d.From >= ls && d.From <= le {
			atTop := d.From == ls || d.To > d.From // a replaced range's: its first line's top
			if atTop && !hasTop || !atTop && !hasBot {
				continue
			}
			y := bot
			if atTop {
				y = top
				if line == 0 {
					y = top + sz*0.5
				}
			} else if line == e.text.LineCount()-1 {
				y = bot - sz*0.5
			}
			Triangle(c, &e.Theme, port.Point{X: e.changeTriX(gw), Y: e.snapPx(y)}, false, d.Dot, &e.triBuf)
			e.recordTriHit(d.BarKey, gw, y, bandH, H)
		}
	}
}

// paintTails draws all end-of-line text on the last visual row of line l
// ([ls, le]): the fold count pill first (when l is a folded head), then any
// Tail spans anchored on the line (d.From in [ls, le]). Clipped by the active
// text clip rect [gw, W]; never moves text, adds a row, or enters the buffer.
func (e *Editor) paintTails(c port.Canvas, s port.Shaper, decs []decor.Span, l lineRef, ls, le int, out, top, rowH, baseOff, W float32) {
	x := e.contentLeft() - out + float32(l.endX()-e.scrollX) + e.charW
	if x >= W {
		return
	}
	drawn := false
	draw := func(txt string, bg port.Color) {
		if txt == "" || x >= W {
			return
		}
		if bg == 0 {
			x += 2 * e.charW // 3*charW after line text, or 2*charW after a preceding tail
		} else if drawn {
			x += e.charW
		}
		if x >= W {
			return
		}
		sl := e.cache.Get(s, txt, e.Font)
		if bg != 0 {
			pad := e.Theme.Space.Unit
			r := port.R(x, top+1, x+sl.Width+2*pad, top+rowH-1)
			c.FillPath(rrect(r, e.Theme.Space.Unit), bg)
			c.Glyphs(sl, 0, len(txt), port.Point{X: x + pad, Y: top + baseOff}, e.Theme.Tertiary)
			x += sl.Width + 2*pad
		} else {
			c.Glyphs(sl, 0, len(txt), port.Point{X: x, Y: top + baseOff}, e.Theme.Tertiary)
			x += sl.Width
		}
		drawn = true
	}
	if n, ok := e.folded(l.i); ok && e.foldOK() {
		draw(foldTail(n), e.Theme.Tints.SelectedRow)
	}
	for _, d := range decs {
		if d.Tail != "" && d.From >= ls && d.From <= le {
			draw(d.Tail, d.TailBg)
		}
	}
}

// ---------------------------------------------------------------- for panes

// TextView returns the revision, text and selections the editor shows now:
// what the reader is looking at, for a caller that must name it (a comment
// is made on a range of a revision).
func (e *Editor) TextView() TextView {
	e.sync()
	return TextView{Rev: e.rev, Text: e.text, Selections: e.sel}
}

// OffsetAt returns the caret stop nearest to a point of the view. ok is
// false before the first frame, when nothing is laid out.
func (e *Editor) OffsetAt(p port.Point) (off int, ok bool) {
	if e.shaper == nil || e.inFrame || e.onBand(p) {
		return 0, false
	}
	e.sync()
	off, _ = e.hit(p)
	return off, true
}

// CharAt is the character p (a point of the view) is on, as the latest
// layout placed it: the bytes [from, to) of the cluster whose glyph box (x
// and advance on the row painted at p.Y, the painter's rowParts) holds p,
// out to whole graphemes; a ligature's box holds all its characters. ok is
// false on no character: blank space right or left of a row's text (past a
// line's or a wrapped row's end, a continuation row's indent), the gutter,
// a fold count or tail, a box, a note or block row, the band, above the
// first or below the last row, a markdown grid row. A blank (space, tab)
// is a character. It moves nothing; OffsetAt is the caret stop.
func (e *Editor) CharAt(p port.Point) (from, to int, ok bool) {
	if e.shaper == nil || e.inFrame {
		return 0, 0, false
	}
	e.sync()
	line, row := e.rowAtY(p.Y)
	l := e.ln(line)
	if at, ok := e.lineAt(p, false); !ok || at != line || row >= l.rows() || e.UnderAt(p).Kind != UnderText || e.gridHit(line) != nil {
		return 0, 0, false
	}
	x, a, b := float64(p.X-(e.contentLeft()-e.lineOutdent(line, nil)))+e.scrollX, -1, -1
	l.rowParts(row, x, x, func(ll *LineLayout, px float64, base, pf, pt int) {
		for _, c := range ll.Clusters {
			if a < 0 && c.Adv > 0 && int(c.Byte) >= pf && int(c.Byte) < pt && x >= px+float64(c.X) && x < px+float64(c.X+c.Adv) {
				a, b = base+int(c.Byte), base+int(c.Byte+c.Len)
			}
		}
	})
	if a < 0 {
		return 0, 0, false
	}
	t := e.lt()
	return l.ls + t.snap(line, a, false), l.ls + t.snap(line, b, true), true
}

// RevealBelow asks the next frame to bring the main caret's row into view
// together with the n lines under its line, as far as the view holds them:
// a reader sent to the head of a block of lines sees the block. Any caret
// change after it takes the request back.
func (e *Editor) RevealBelow(h port.Host, n int) {
	if e.inFrame || n <= 0 {
		return
	}
	e.needReveal, e.revealBelow, e.revealJump, e.revealClick = true, n, false, false
	h.Invalidate()
}

// RevealOffset asks the next frame to bring the row of byte off of the
// current text into view by the jump rule (JumpScroll: nothing scrolls if
// the row is wholly in view, else it is put in the middle); the caret and
// the selections stay where they are (find's current match while the query
// is typed). In a List the List scrolls (List.RevealOffset). A person's
// scroll, or any move of the caret, before the frame takes the request
// back: the caret is then what is shown.
func (e *Editor) RevealOffset(h port.Host, off int) {
	if e.inFrame {
		return
	}
	e.revealOff, e.revealOn = off, true
	h.Invalidate()
}

// clipReveal is revealOff within the current text, on a character boundary.
func (e *Editor) clipReveal() int {
	return e.text.ClipOffset(max(0, min(e.revealOff, e.text.Len())), rope.Left)
}

// Jump makes [from, to) of the current text the only selection and shows
// it by the one rule of a jump (view/DECISIONS.md "One reveal rule for
// every jump"; JumpScroll): wholly in view, only the caret moves;
// otherwise the next frame puts it in the middle of the view, as near as
// the file's ends allow, on the layout that frame paints (wrapped rows,
// a file not laid out yet). Every jump calls it: go to line, definition,
// find next, a place opened at lines, back. A person's scroll before that
// frame takes the scroll back; any other caret change replaces it.
func (e *Editor) Jump(h port.Host, from, to int) { e.selectRange(h, from, to, true) }

// ScrolledVertically says the person moved the view up or down (the wheel,
// a scrollbar drag): a jump's scroll not yet shown (Jump, RevealOffset) is
// taken back, his scroll wins. The caret stays where the jump put it. A
// sideways scroll is not this (it leaves the jump's rows where they are).
func (e *Editor) ScrolledVertically() {
	if e.revealJump {
		e.needReveal, e.revealJump = false, false
	}
	e.revealOn = false
	e.caretPin = caretPin{}
}

// RowInView is where the row of byte off of the current text lies in the
// view's coordinates by the layout as it is now (rows wrapped as painted):
// its top and bottom, and the height of the text area. ok false before the
// first frame. A row is wholly in view when 0 <= top and bot <= viewH; a
// jump's caller tests where its target landed with it.
func (e *Editor) RowInView(off int) (top, bot, viewH float32, ok bool) {
	if e.shaper == nil || e.lineH <= 0 {
		return 0, 0, 0, false
	}
	e.sync()
	off = e.text.ClipOffset(max(0, min(off, e.text.Len())), rope.Left)
	line, row, _ := e.caretPos(off)
	top = e.rowTop(line, row)
	return top, top + float32(e.heights().RowHeight(line).Px()), e.viewH(), true
}

// XInView is CharInView's x.
func (e *Editor) XInView(off int) (x float32, ok bool) {
	x, _, ok = e.CharInView(off)
	return x, ok
}

// CharInView is where the character at byte off is painted now, in the
// view's coordinates: its x and its own row's top, whatever the caret's wrap
// affinity. ok false before the first frame. It moves nothing.
func (e *Editor) CharInView(off int) (x, top float32, ok bool) {
	if e.shaper == nil || e.lineH <= 0 {
		return 0, 0, false
	}
	e.sync()
	p := e.pt(e.text.ClipOffset(max(0, min(off, e.text.Len())), rope.Left))
	row, cx := e.ln(p.Line).caretRX(p.Col, false)
	return e.viewXLine(p.Line, cx), e.rowTop(p.Line, row), true
}

// SelectRange makes [from, to) of the current text the only selection and
// brings it into view scrolling as little as the keys do: a click's caret,
// an input's text selected. A jump to a place is Jump.
func (e *Editor) SelectRange(h port.Host, from, to int) { e.selectRange(h, from, to, false) }

// SelectFrom makes the main range of s, a selection copied from another
// view of the same text (the other side, a results tab, a review excerpt,
// back), the only selection here, its direction kept (SelectRange and Jump
// take from <= to). jump: shown by the jump rule (Jump), else as
// SelectRange shows it.
func (e *Editor) SelectFrom(h port.Host, s selection.Set, jump bool) {
	if e.inFrame {
		return
	}
	m := s.Main()
	e.selectRange(h, m.From(), m.To(), jump)
	if n := e.text.Len(); m.Head < m.Anchor && m.Anchor <= n {
		e.setSel(0, selection.Range{Anchor: m.Anchor, Head: m.Head}) // backward: the caret at its start
		e.snapSelection(false)
	}
}

func (e *Editor) selectRange(h port.Host, from, to int, jump bool) {
	if e.inFrame {
		return
	}
	e.sync()
	n := e.text.Len()
	from = max(0, min(from, n))
	to = max(from, min(to, n))
	e.placeSel(h, jump, 0, selection.Range{Anchor: from, Head: to})
}

// jumpSel is Jump for several cursors at once (cursor.matchingBracket):
// rs (of the current text) become the selections, and the main one is
// shown by the one rule of a jump.
func (e *Editor) jumpSel(h port.Host, main int, rs ...selection.Range) {
	if e.inFrame {
		return
	}
	e.sync()
	e.placeSel(h, true, main, rs...)
}

func (e *Editor) placeSel(h port.Host, jump bool, main int, rs ...selection.Range) {
	e.endComposition()
	e.CancelUndo() // a jump on the person's behalf: a pending undo is off
	e.caretPin = caretPin{}
	e.setSel(main, rs...)
	e.goalsOK = false
	if e.shaper == nil {
		e.needReveal, e.revealBelow, e.revealJump, e.revealOn = true, 0, jump, false
		return
	}
	e.touched(h, e.keyMargin())
	e.revealJump = jump
}

// PutBack puts the caret at off and line top at the view's top, without
// bringing the caret into view: a tab's place kept across a restart
// (embed's StateDir). Both are clamped to the current text; it is not a
// jump (no reveal, no pending undo kept).
func (e *Editor) PutBack(off, top int) {
	if e.inFrame {
		return
	}
	e.sync()
	e.endComposition()
	e.CancelUndo()
	e.caretPin = caretPin{}
	off = e.text.ClipOffset(max(0, min(off, e.text.Len())), rope.Left)
	e.setSel(0, selection.Range{Anchor: off, Head: off})
	e.goalsOK = false
	top = max(0, min(top, e.text.LineCount()-1))
	e.placeAnchor(e.text.LineStart(top), 0)
}

// Focused reports whether the editor has the keyboard.
func (e *Editor) Focused() bool { return e.focused }

// LineHeight is the height of a row in logical px (0 before the first
// frame).
func (e *Editor) LineHeight() float32 { return e.lineH }

// ContentHeight is the height of all the rows of the text as laid out now
// (wrapped at the width of the last frame; a line not laid out yet counts
// as one row); 0 before the first frame. A host sizing the view to its text
// (the comment box) asks it.
func (e *Editor) ContentHeight() float32 {
	if e.lineH <= 0 {
		return 0
	}
	e.sync()
	return float32(e.heights().Total().Px())
}
