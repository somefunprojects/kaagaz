package view

import (
	"bytes"
	"path/filepath"
	"strconv"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/godecl"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// The sticky function header (DECISIONS "Sticky function header"): in the
// file pane's editor on a .go file, while the top row of the view is inside
// a top-level func, method or type whose first line is above the view, that
// line is painted pinned over the top row, one row high. The band covers
// the row under it: that row is not painted (PaintedRows, Aim, SeenAsIs see
// it as not whole), and every reader of a point (hit, OffsetAt, GutterAt,
// MarkAt, BoxAt, the comment button, row blocks) treats the band as no
// text. A click on it puts the caret at the start of the declaration's
// line, that line the top row; nothing else lands there.

// stickyState is the band the latest frame painted, and a press on it.
type stickyState struct {
	band      paintedBand
	bandPress bool // the press in progress began on the band
	bandHover bool // the pointer is over the band (its shape)
	// revealClick: the pending reveal is a click's (the pointer's): it
	// reserves no row (usableView)
	revealClick bool
	// cover is how much of the view's top a List's pinned header covers
	// at the next frame (List.paintPin), set by the List before each frame
	// of an item's editor: a band of no line, painted by the List. What it
	// covers is the band's: not painted, not whole, no point of the text.
	cover float32
}

// paintedBand is what a frame painted pinned: line, of snap, starting at
// byte off, reading text, in r (view coordinates). ok false: none. line -1:
// a List's pinned header over an item's editor (cover), not a line.
type paintedBand struct {
	ok   bool
	snap *buffer.Snapshot
	line int
	off  int
	text string
	r    port.Rect
}

// IsGo reports whether path names a Go source file.
func IsGo(path string) bool { return filepath.Ext(path) == ".go" }

// goDecl is the top-level declaration of the current text whose lines hold
// line, from the document's memo (godecl.Memo: one whole parse per
// revision, off the frame for a big text); none where no band is painted,
// and none while that parse is under way (known false then).
func (e *Editor) goDecl(line int) (d godecl.Decl, ok, known bool) {
	if !e.Sticky || e.embedded || e.windowed() || e.Doc == nil || !IsGo(e.Doc.Path) || e.text.Len() > godecl.MaxBytes {
		return godecl.Decl{}, false, true // never a band here
	}
	if e.snap == nil || e.snap.Rev() != e.rev {
		return godecl.Decl{}, false, false
	}
	r := e.snap.Text() // a snapshot's text never changes: a parse elsewhere may read it
	return e.Doc.decls.Try(uint64(e.rev), r.Len(), func() []byte {
		var b bytes.Buffer
		b.Grow(r.Len())
		r.WriteTo(&b)
		return b.Bytes()
	}, line, e.parseElsewhere)
}

// parseElsewhere runs a whole parse of a big text off the frame (Memo.Try)
// and asks for a frame when it is done. Until then no band is painted:
// absent, never of another revision.
func (e *Editor) parseElsewhere(parse func()) {
	wake := e.wake.Load()
	safego.Go("view: sticky header parse", e.Doc.panicked, func() {
		parse()
		if wake != nil && *wake != nil {
			(*wake)()
		}
	})
}

// stickyLine is the line the band pins at the scroll position as it is, or
// -1: the first line of the declaration the top row of the view is in, when
// that line is wholly above the view (never the partly scrolled top row
// itself).
func (e *Editor) stickyLine() int {
	line, _ := e.bandAt(e.scrollYU())
	return line
}

// bandAt is the line a band would pin with the view's top at document y,
// -1 for none (stickyLine's rule); known false while the text's parse has
// not landed (a band may come at that y once it does).
func (e *Editor) bandAt(y Units) (line int, known bool) {
	if !e.Sticky || e.embedded || e.lineH <= 0 || e.tree.Err() != nil || e.short() {
		return -1, true
	}
	top, _ := e.heights().RowAt(y)
	if top == 0 {
		return -1, true // nothing is above the first line
	}
	d, ok, known := e.goDecl(top)
	if !ok || d.Line >= top {
		return -1, known
	}
	return d.Line, true
}

// onBand reports whether p (view coordinates) is on the band the latest
// frame painted.
func (e *Editor) onBand(p port.Point) bool {
	r := e.band.r
	return e.band.ok && p.X >= r.Min.X && p.X < r.Max.X && p.Y >= r.Min.Y && p.Y < r.Max.Y
}

// bandBottom is where the text the latest frame painted begins: below the
// band, or the view's top.
func (e *Editor) bandBottom() float32 {
	if e.band.ok {
		return e.band.r.Max.Y
	}
	return 0
}

// paintBand paints line pinned at the top of a view W wide (Frame records it).
func (e *Editor) paintBand(c port.Canvas, s port.Shaper, line int, W float32) {
	h := e.lineH
	text := e.line(line)
	if n := int(W/max(1, e.charW))*4 + 64; len(text) > n { // no more than the row can show
		for n > 0 && !utf8.RuneStart(text[n]) {
			n--
		}
		text = text[:n]
	}
	c.PushClip(port.R(0, 0, W, h))
	c.Fill(port.R(0, 0, W, h), e.Theme.Tints.Heading)
	base := e.baseOff()
	if !e.NoGutter && !e.proseGutterOn() {
		num := strconv.Itoa(line + 1)
		sl := e.cache.Get(s, num, e.Font)
		c.Glyphs(sl, 0, len(num), port.Point{X: e.snapPx(e.numRight() - sl.Width), Y: base}, e.Theme.LineNumber)
	}
	ll := e.cache.layout(s, text, e.Font, float32(e.TabWidth)*e.charW, false, 0, nil)
	x, end := e.textLeft(), len(text)
	for _, cl := range ll.Clusters { // whole glyphs only: the row is cut where one would not fit
		if x+cl.X+cl.Adv > W+0.5 {
			end = int(cl.Byte)
			break
		}
	}
	if e.tabsDrawn() { // as the line draws them unpinned, over the band and under the text (tabs.go)
		e.paintTabs(c, s, ll, x, 0, base, h, 0, end, leadOf(text, e.TabSign), nil)
	}
	for _, r := range ll.Runs {
		if a, b := r.Base+r.From, min(r.Base+r.To, end); a < b {
			c.Glyphs(r.Shaped, a-r.Base, b-r.Base, port.Point{X: x + r.X, Y: base}, e.Theme.Style(r.Style))
		}
	}
	if end < len(e.line(line)) && W > x { // cut: it fades at the edge, as a cut line of the text does
		CutFade(c, &e.Theme, W-min(e.Theme.Space.Fade, (W-x)/4), W, 0, h, true, e.Theme.Tints.Heading)
	}
	c.Fill(port.R(0, h-e.Theme.Space.Divider, W, h), e.Theme.Hairline)
	c.Pop()
}

// bandJump is a click on the band: the caret to the start of the line it
// showed, where that line is now, and the line the top row. If someone
// changed that line since it was painted, nothing is done (R84: a press
// goes to what was painted; the person's own edits count as seen).
func (e *Editor) bandJump(h port.Host) {
	b := e.band
	if b.line < 0 {
		return // a List's pinned header: its presses are the List's (List.headPress)
	}
	e.sync()
	off, ok := b.off, b.ok
	if ok && b.snap.Rev() != e.rev {
		cs, err := e.snap.ChangesSince(b.snap.Rev())
		off, _ = cs.MapPos(off, rope.Right, change.Simple)
		ok = err == nil
	}
	off = e.text.LineStart(e.text.OffsetToPoint(min(off, e.text.Len())).Line)
	// only someone else's edit of that line refuses; the person's own, and
	// edits elsewhere, do not (R84, the same walk as a comment key's)
	if was, seen := e.seenLines(off, off, 0); !ok || !seen || was != b.line || e.aimSnap != b.snap {
		e.Say("Line changed — try again")
		h.Invalidate()
		return
	}
	e.Jump(h, off, off) // the one rule of a jump, in the usable view (usableView)
}

// usableView is the view a reveal fits its target in and places it in:
// its top y (document Units) and height, and res, the part of the real view
// above it. Every reveal computes in it (settle's RevealSpan with its margin
// and spans, jumpTo's jumpSpan clip and JumpScroll centre, showBox) and
// scrolls the real view to the y it finds less res: a fit is never measured
// in one view and placed in another.
//
// res is the top row in a Go file of the file pane, whose top row a band
// may cover. Where the view stays (moving false: is the target already on
// screen?) the row is reserved only if a band would be painted at the
// scroll as it is, or may be (the text's parse has not landed): a target on
// the top row with no declaration wholly above it is on screen. Where the
// view moves (moving true) the band at the new place is not known before it
// is laid out, so the row is reserved whether or not a band will show
// there; a reveal that scrolls then fits and places in that view alone. None
// for a click's reveal (revealClick: where the person pointed, never on the
// band; a click on the top row scrolls nothing), and none in a pane under
// minRows rows (see stickyLine).
func (e *Editor) usableView(click, moving bool) (y, H, res Units) {
	y, H = e.scrollYU(), ToUnits(float64(e.viewH()))
	if !e.Sticky || e.embedded || e.windowed() || e.Doc == nil || !IsGo(e.Doc.Path) ||
		e.text.Len() > godecl.MaxBytes || click || e.short() {
		return y, H, 0
	}
	if line, known := e.bandAt(y); !moving && known && line < 0 {
		return y, H, 0
	}
	res = ToUnits(float64(e.lineH))
	return y + res, H - res, res
}

// minRows is the shortest pane that shows the band: the band and two rows
// of text, a target's row and one of context. In a shorter one the band
// would take half the view or all of it; it shows none and reserves none.
const minRows = 3

// short reports whether the pane is under minRows rows tall.
func (e *Editor) short() bool { return e.viewH() < minRows*e.lineH-0.5 }

// bandCursor sets the pointer's shape when it crosses the band's edge.
func (e *Editor) bandCursor(h port.Host, p port.Point) {
	if on := e.onBand(p); on != e.bandHover {
		e.bandHover = on
		if on {
			h.SetCursor(port.CursorPointer)
		} else {
			h.SetCursor(port.CursorText)
		}
	}
}

// StickyBand is the sticky header the latest frame painted: the line it
// showed (of that frame's text) and where, in view coordinates.
func (e *Editor) StickyBand() (line int, r port.Rect, ok bool) {
	return e.band.line, e.band.r, e.band.ok && e.band.line >= 0
}

// UncoverCaret brings the main caret's row out from under the band the
// latest frame painted, at the next frame, and reports whether it was
// under it: a comment key refused there (the row was not painted) then
// finds it painted at the next press.
func (e *Editor) UncoverCaret(h port.Host) bool {
	if !e.band.ok || e.lineH <= 0 {
		return false
	}
	e.sync()
	l, r, _ := e.caretPos(e.sel.Main().Head)
	if top := e.rowTop(l, r); top >= e.band.r.Max.Y-0.5 || top+e.lineMetrics(l).rowH <= 0 {
		return false
	}
	e.needReveal, e.revealMargin, e.revealBelow, e.revealJump = true, e.keyMargin(), 0, false // as a key's
	h.Invalidate()
	return true
}
