package view

import (
	"hash/fnv"
	"iter"
	"math"
	"slices"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// What a frame put on the screen, row by row: the comment gestures ask it
// (SeenAsIs, R84, R93), and presses aim by it. Nothing here is read from a
// buffer or a source "as it is now": it is what the frame drew.

// PaintedLine is what a frame painted of one line of an editor's text.
type PaintedLine struct {
	Line    int     // the line, in the snapshot painted
	Rows    int     // the rows the line takes at the width painted
	Y       float32 // the top of its first row, in the view's coordinates as painted
	RowH    float32 // the height of each row of this line, as painted
	TextTop float32 // offset from row top to glyph ascent top, as painted
	TextBot float32 // offset from row top to glyph descent bottom, as painted
	// R0..R1 are the rows painted whole, top to bottom (R0 > R1: none).
	R0, R1 int
	// SeenFrom..SeenTo, and the spans of SeenMore after it, are the bytes
	// of the line the frame showed whole between the view's sides, cut or
	// not (seenBytes): what counts as seen is these bytes as painted, never
	// the line's layout now (a fence opened above, highlighting arriving, a
	// new font or width rewraps or restyles it without painting it). Several
	// spans only where a wrapped row runs past the edge of a pane narrower
	// than a row's four cells; nil otherwise.
	SeenFrom, SeenTo int
	SeenMore         [][2]int
	// Grid: the line was drawn as a row of its table's grid, not as text
	// (mdtable.go); no row of it is whole and none of it is seen.
	Grid bool
}

// PaintedItem is what a frame of a List painted of one item.
type PaintedItem struct {
	ID ItemID
	// A header: Rows is the rows its cells were laid out on at the width
	// painted, R0..R1 those painted whole (R0 > R1: none). Cut: some of
	// what its cells say is beyond the side of the view (a row that does
	// not wrap, HeadRow.Wrap).
	// A text item: Head false; its editor's PaintedRows say what it painted.
	Head   bool
	Rows   int
	R0, R1 int
	Cut    bool
}

type paintedState struct {
	paintedSnap  *buffer.Snapshot
	paintedLines []PaintedLine
	paintedRowAt []rowAt // where each row painted of a wrapped short line begins
	// aimSnap and aimLines are the latest frame's lines again, for a press and
	// a comment key aimed at it (R84; Aim, SeenAsIs): kept when a size change
	// forgets the record above (R78), as the screen still shows that frame;
	// gone when a frame did not paint the editor (ForgetAim).
	aimSnap  *buffer.Snapshot
	aimLines []PaintedLine
	aimRows  []rowAt
	aimY     Units // the scroll painted at
	// paintX and aimX are the content x the view showed whole, left and
	// right, and the margin a reveal keeps at a side (SeenRange)
	paintX, aimX [3]float64
}

// HostSelected and PersonSelected say who put the selection. Since R93
// whose it is does not matter: a comment gesture acts on a selection only
// if the latest frame showed all of it as it is now, whoever made it
// (SeenAsIs). Both are kept for hosts and do nothing.
func (e *Editor) HostSelected() {}

// PersonSelected: see HostSelected.
func (e *Editor) PersonSelected() {}

// ForgetAim says the latest frame did not paint the editor.
func (e *Editor) ForgetAim() { e.aimSnap, e.band = nil, paintedBand{} }

// Aim resolves a press at p (the editor's coordinates) against the rows the
// latest frame painted (R84): where the byte painted at p is now (both
// coordinates: a caller presses at the point returned, never at p's x; a
// press in the gutter keeps its x), on the visible part of its row, or false
// when no frame painted the editor, or the line of that row was changed
// since by someone else or is gone. Off the rows painted whole, p stands if
// neither the text nor the scroll moved since.
func (e *Editor) Aim(p port.Point) (port.Point, bool) {
	if e.onBand(p) {
		return p, true // the sticky header's: no row of the text (sticky.go)
	}
	if e.sync(); e.aimSnap == nil { // the text as the press will find it
		return p, false
	}
	same := e.aimSnap.Rev() == e.rev && e.scrollYU() == e.aimY // nothing moved: p is on what was painted
	if same || len(e.aimLines) == 0 {
		return p, same
	}
	pl := e.aimLines[0] // the painted row under p, or the nearest (below the text: the last), cut rows too
	for _, l := range e.aimLines {
		if p.Y >= l.Y {
			pl = l
		}
	}
	rh := pl.RowH
	if rh <= 0 {
		rh = e.lineH
	}
	r := min(max(int((p.Y-pl.Y)/rh), 0), pl.Rows-1)
	ln, ok := e.aimSnap.Text().LineStart(pl.Line), false
	cs, err := e.snap.ChangesSince(e.aimSnap.Rev())
	if ln, _ = cs.MapPos(ln, rope.Right, change.Simple); err == nil {
		was, seen := e.seenLines(ln, ln, 1)
		ok, ln = seen && was == pl.Line, e.text.OffsetToPoint(ln).Line
	}
	ok = ok && e.gridShown(ln) == nil // a grid's columns may have moved since: press again (mdtable.go)
	// a row that went under the band since is out of the view: the press
	// would land on the band (a List's pin: its own press)
	if at, in := e.aimAt(pl.Line, r, ln, p); ok && in {
		return at, at.Y >= e.bandBottom() && at.Y < e.viewH()
	}
	y := e.visibleY(ln, r, p.Y+e.rowTop(ln, r)-pl.Y-float32(r)*rh)
	return port.Point{X: p.X, Y: y}, ok && y >= e.bandBottom() && y < e.viewH() // scrolled out of the view since: press again
}

// visibleY is y if it is on the visible part of row row of line (below the
// band, inside the view), else the middle of that part; y as given when
// none of the row is visible (Aim then refuses: press again). A press at
// it hits that row.
func (e *Editor) visibleY(line, row int, y float32) float32 {
	top := e.rowTop(line, row)
	rh := float32(e.heights().RowHeight(line).Px())
	if rh <= 0 {
		rh = e.lineH
	}
	lo, hi := max(top, e.bandBottom(), 0), min(top+rh, e.viewH())
	if lo < hi && (y < lo || y >= hi) {
		return (lo + hi) / 2
	}
	return y
}

// whole reports whether a row from top to bot (view coordinates) is all
// inside a view H high, to half a pixel.
func whole(top, bot, H float32) bool { return top >= -0.5 && bot <= H+0.5 }

// PaintedRows is what the editor's last frame painted: the snapshot and the
// lines with the rows of each that are whole in the view. nil while no
// frame was painted, and after a frame that could not be painted from one
// layout (it asks for another).
func (e *Editor) PaintedRows() (*buffer.Snapshot, []PaintedLine) {
	return e.paintedSnap, e.paintedLines
}

// ForgetPainted drops what the editor's last frame painted. A host that
// paints the editor inside frames of its own calls it at the start of each
// of them so PaintedRows holds only what the latest frame painted (none if
// it did not paint the editor).
func (e *Editor) ForgetPainted() {
	e.paintedSnap, e.paintedLines, e.paintedRowAt = nil, e.paintedLines[:0], e.paintedRowAt[:0]
}

// rowAt is row row of line line as painted: its one part (a short line's
// wrapped row), with the layout it was drawn from: columns [from, to) of
// ll, whose column 0 is the line's column base, at content x px; soft, the
// row ended at a soft break. All of the snapshot painted (aimSnap).
type rowAt struct {
	line, row      int
	ll             *LineLayout
	px             float64
	out            float32 // lineOutdent as painted
	base, from, to int
	soft           bool
}

// aimAt is where the byte painted under p, in row r of the painted line
// was (the current line ln, its text unchanged), stands in the rows as they
// are now: a line's rows can break elsewhere with its text the same (in
// markdown they hang by the lines above it, R83). The press goes to those
// bytes, not to the row of that number: the column is found in the row as
// painted (its own layout, origin and columns: a press past its end is at
// its end, never in a row that was not painted), then shown where it is now.
func (e *Editor) aimAt(was, r, ln int, p port.Point) (port.Point, bool) {
	k := slices.IndexFunc(e.aimRows, func(a rowAt) bool { return a.line == was && a.row == r })
	l := e.ln(ln)
	if k < 0 || l.long != nil || !l.wrapped() {
		return p, false
	}
	a := e.aimRows[k]
	if p.X < e.gutterW() {
		return p, false // the gutter's (a mark, the comment button): its x stands, the row by number
	}
	rr := rowRef{ll: a.ll, px: a.px, base: a.base, from: a.from, to: a.to, soft: a.soft} // the row as painted
	col := e.colAtRowX(ln, rr, float64(p.X-(e.contentLeft()-a.out))+e.scrollX)
	row, _ := l.caretRX(col, rr.soft && col == rr.c1() && col > rr.c0())
	cx := l.row(row).hitX(col)
	outNow := e.lineOutdent(ln, l.ll)
	maxW := float64(e.wrapW + outNow)
	if cx > maxW && row+1 < l.rows() && l.row(row+1).c0() == col {
		// the end of a row whose last blank hangs past the edge: no press
		// on the row reaches it; the same offset starts the next row
		row++
		cx = l.row(row).hitX(col)
	}
	cx = min(cx, maxW)
	rh := float32(e.heights().RowHeight(ln).Px())
	if rh <= 0 {
		rh = e.lineH
	}
	return port.Point{X: e.viewXLine(ln, cx), Y: e.visibleY(ln, row, e.rowTop(ln, row)+rh/2)}, true
}

// hitX is a content x in row r that a press hits as column col: inside the
// cluster that begins at col, on its leading side (left for left-to-right
// text, right for right-to-left), else inside the one that ends there, on
// its trailing side. Never a caret's x: at a change of direction that edge
// is also another cluster's, which a press there would hit.
func (r rowRef) hitX(col int) float64 {
	p := r.partAt(col)
	c := col - p.base
	end, endX := false, 0.0
	for _, cl := range p.ll.Clusters {
		b, n := int(cl.Byte), int(cl.Byte+cl.Len)
		if cl.Adv <= 0 || b < p.from || n > p.to {
			continue
		}
		lead, trail := cl.X+cl.Adv/4, cl.X+cl.Adv*3/4
		if cl.RTL {
			lead, trail = trail, lead
		}
		if b == c {
			return p.px + float64(lead)
		}
		if n == c {
			end, endX = true, p.px+float64(trail)
		}
	}
	if end {
		return endX
	}
	return r.caretX(col)
}

// HeadSig names what a header row says and how it is laid out: its kind,
// whether it wraps, and its cells' roles and texts (not the state of a mark
// control, which is not text).
func HeadSig(h *HeadRow) uint64 {
	if h == nil {
		return 0
	}
	f := fnv.New64a()
	wrap := byte(0)
	if h.Wrap {
		wrap = 1
	}
	f.Write([]byte{byte(h.Kind), wrap})
	for _, c := range h.Cells {
		code := byte(0)
		if c.Code {
			code = 1
		}
		f.Write([]byte{0, byte(c.Role), code})
		f.Write([]byte(c.Text))
	}
	return f.Sum64()
}

// SeenAsIs is the one answer every comment gesture asks (cmd-K,
// cmd-shift-K, cmd-alt-K, the gutter's "+"; ui codeMoved). selected: is
// [from, to) of the current text a selection the latest frame showed all
// of, exactly as it is now: every byte of it painted between the view's
// sides, on rows painted whole (below the sticky band), its lines changed
// by no one since (allSeen; R93: whoever made the selection). Not
// selected (the caret's line, a gutter drag over lines): were the lines in
// the latest frame (a whole row of each) and are their bytes what it
// painted; the person's own edits since count as seen on the lines they
// touch (R84, R90(1)). An end at a line's start, after the start, is not
// that line. Edits elsewhere never count.
func (e *Editor) SeenAsIs(from, to int, selected bool) bool {
	if selected {
		_, ok := e.seenLines(from, to, 2)
		return ok && e.allSeen(from, to)
	}
	_, ok := e.seenLines(from, to, 2)
	return ok
}

// allSeen reports whether every byte of [from, to) of the current text was
// painted whole by the latest frame, as it is now: each line's part of it
// by seenRange, whole (rows whole, every column inside the view's sides,
// the line untouched since). A line break is not a column: a part that is only one
// (an empty line, the end at a line's start) asks nothing of it.
func (e *Editor) allSeen(from, to int) bool {
	if e.aimSnap == nil || from > to || to > e.text.Len() {
		return false
	}
	t := e.text
	for ln := t.OffsetToPoint(from).Line; ln < t.LineCount(); ln++ {
		a, b := max(from, t.LineStart(ln)), min(to, t.LineEnd(ln))
		if a > to || a == to && to > from {
			break
		}
		if a < b && !e.seenRange(a, b, true) {
			return false
		}
	}
	return true
}

// paintedAll reports whether the latest frame painted every byte of every
// range of s (allSeen).
func (e *Editor) paintedAll(s selection.Set) bool {
	for _, r := range s.Ranges() {
		if !r.Empty() && !e.SeenAsIs(r.From(), r.To(), true) {
			return false
		}
	}
	return true
}

// SelectionFits reports whether [from, to) of the current text can be on
// the screen all at once: its rows no taller than the view, and, not
// wrapped, the union of its lines' column spans no wider than the text
// area. One that
// cannot is never painted whole, so a key that needs it painted (the
// comment keys on a host's or a jump's selection) must say what to do
// instead of "press again".
func (e *Editor) SelectionFits(from, to int) bool {
	if e.shaper == nil || e.lineH <= 0 {
		return true // no frame yet: the first one will tell
	}
	e.sync()
	n := e.text.Len()
	from, to = max(0, min(from, n)), max(0, min(to, n))
	t := e.text
	end := to
	if to > from && t.OffsetToPoint(to).Col == 0 {
		to-- // the end at a line's start is the line before's
	}
	fl, fr, _ := e.caretPos(from)
	ll, lr, _ := e.caretPos(to)
	_, H, _ := e.usableView(false, true) // the rows a frame paints uncovered wherever it scrolls: less the sticky band's
	llH := float32(e.heights().RowHeight(ll).Px())
	if llH <= 0 {
		llH = e.lineH
	}
	if e.rowTop(ll, lr)+llH-e.rowTop(fl, fr) > float32(H.Px())+0.5 {
		return false
	}
	if e.wrapW > 0 {
		return !e.hangsIn(fl, ll, from, end)
	}
	// one sideways scroll must show every line's part: the union of their
	// column spans fits, not each alone
	textW := float64(max(0, e.size.X-e.textLeft()))
	lo, hi := math.Inf(1), math.Inf(-1)
	for ln := fl; ln <= ll; ln++ {
		a, b := max(from, t.LineStart(ln)), min(to, t.LineEnd(ln))
		_, _, x0 := e.caretPos(a)
		_, _, x1 := e.caretPos(b)
		lo, hi = min(lo, x0), max(hi, x1)
	}
	return hi-lo <= textW+0.5
}

// hangsIn reports whether bytes [from, to) of lines fl..ll, wrapped, hold
// what a frame never shows at this width: a blank that draws a mark past
// the edge at a soft break and the rest of its row (rowHang, the rule
// seenBytes keeps). No scroll shows it, so such a
// selection does not fit (R60a: never "press again" in a loop).
func (e *Editor) hangsIn(fl, ll, from, to int) bool {
	textW := float64(max(0, e.size.X-e.textLeft()))
	lrs := make([]lineRef, 0, ll-fl+1)
	for ln := fl; ln <= ll; ln++ {
		lrs = append(lrs, e.ln(ln))
	}
	decs := e.decorations(lrs)
	for _, l := range lrs {
		for row := range l.rows() {
			hung := false
			l.rowParts(row, e.scrollX, e.scrollX+textW+float64(e.charW), func(lay *LineLayout, px float64, pbase, pf, pt int) {
				if h := e.rowHang(decs, lay, px, l.ls+pbase, pf, pt, textW+0.5); h >= 0 {
					a, b := l.ls+pbase+h, l.ls+pbase+pt
					if row == l.rows()-1 {
						b++ // the line's end, not seen either
					}
					hung = hung || from < b && a < to
				}
			})
			if hung {
				return true
			}
		}
	}
	return false
}

// HostSel reports whether the latest frame did not show all of the
// selection as it is now: the question the comment gestures ask
// (SeenAsIs), answered on demand, no state kept. The name is from before
// R93, when it said who put the selection.
func (e *Editor) HostSel() bool {
	e.sync()
	return !e.paintedAll(e.sel)
}

// seenBytes is what of line l the rows r0..r1 show whole between the
// view's sides at the scroll now (PaintedLine.SeenFrom, SeenTo, SeenMore),
// asked while painting, from the layout painted (no layout asked). Wrapped
// at a width the text area holds, a row's bytes all show (a plain space
// hanging past the edge at a soft break shows no text), but for a blank that
// draws a mark past the edge and what follows it (rowHang; decs the line's
// decorations, ls its offset). Otherwise (not
// wrapped, or a pane narrower than the four cells a wrapped row takes at
// least, syncWrap) a byte counts only if its cluster lies between the
// sides, and the line's end if its caret place does.
func (e *Editor) seenBytes(l lineRef, r0, r1 int, textW float32, decs []decor.Span, ls int) (from, to int, more [][2]int) {
	if r0 > r1 {
		return 0, 0, nil
	}
	var spans [][2]int
	add := func(a, b int) {
		if n := len(spans); n > 0 && a <= spans[n-1][1] && b >= spans[n-1][0] {
			spans[n-1] = [2]int{min(spans[n-1][0], a), max(spans[n-1][1], b)}
			return
		}
		spans = append(spans, [2]int{a, b})
	}
	sx, ex := e.scrollX-0.5, e.scrollX+float64(textW)+0.5
	fits := l.wrapped() && e.wrapW <= textW
	for row := r0; row <= r1; row++ {
		l.rowParts(row, e.scrollX, ex, func(ll *LineLayout, px float64, pbase, pf, pt int) {
			if fits {
				if h := e.rowHang(decs, ll, px, ls+pbase, pf, pt, float64(textW)+0.5); h >= 0 {
					add(pbase+pf, pbase+h)
					return // its end, and the line's, are not on screen
				}
				add(pbase+pf, pbase+pt)
			} else {
				for _, c := range ll.Clusters {
					if int(c.Byte) < pf || int(c.Byte) >= pt {
						continue
					}
					if x := px + float64(c.X); x >= sx && x+float64(c.Adv) <= ex {
						add(pbase+int(c.Byte), pbase+int(c.Byte+c.Len))
					}
				}
			}
			if pbase+pt == l.n { // the line's end, if its caret place was on screen
				if x := px + float64(ll.CaretX(pt)); fits || x >= sx && x <= ex {
					add(l.n, l.n)
				}
			}
		})
	}
	if len(spans) == 0 {
		return 0, 0, nil
	}
	if len(spans) > 1 {
		more = spans[1:]
	}
	return spans[0][0], spans[0][1], more
}

// seenSpan reports whether bytes [c0, c1) of a painted line lie in one of
// the spans it showed (PaintedLine.SeenFrom..SeenTo, SeenMore); an empty
// range at a span's end is in it.
func (pl PaintedLine) seenSpan(c0, c1 int) bool {
	in := func(a, b int) bool { return c0 >= a && c1 <= b && (c0 < b || c0 == c1) }
	if in(pl.SeenFrom, pl.SeenTo) {
		return true
	}
	return slices.ContainsFunc(pl.SeenMore, func(sp [2]int) bool { return in(sp[0], sp[1]) })
}

// seenStart reports whether byte c0 of a painted line was shown, the span
// holding it running to its end (for replace's "its start, and as much as
// fits").
func (pl PaintedLine) seenStart(c0 int) (end int, ok bool) {
	for _, sp := range append([][2]int{{pl.SeenFrom, pl.SeenTo}}, pl.SeenMore...) {
		if c0 >= sp[0] && c0 < sp[1] {
			return sp[1], true
		}
	}
	return 0, false
}

// ownSpans is where the person's own edits since the latest frame left
// their text, in the current text: [start, end] of each, a deletion a
// point. A line one of them meets counts as seen (R90(1)).
func (e *Editor) ownSpans(ens []buffer.Entry) [][2]int {
	var out [][2]int
	for i, en := range ens {
		if en.Actor != Human || e.Doc != nil && e.Doc.FromDisk(en.Rev) {
			continue
		}
		for _, ed := range en.Inverse.Edits() { // in the text after the entry: what it put there
			a, b := ed.Start, ed.End
			for _, later := range ens[i+1:] {
				a, _ = later.Changes.MapPos(a, rope.Left, change.Simple)
				b, _ = later.Changes.MapPos(b, rope.Right, change.Simple)
			}
			out = append(out, [2]int{a, max(a, b)})
		}
	}
	return out
}

// seenLines is SeenAsIs, and the first of the lines in the text painted. The
// person's own edits since that frame count as seen: the entries are walked
// back to it, and only someone else's must leave the lines' bytes as they
// were.
func (e *Editor) seenLines(from, to, rows int) (int, bool) {
	if e.aimSnap == nil {
		return 0, false
	}
	var ens []buffer.Entry
	for en := range e.snap.Entries(e.aimSnap.Rev()) {
		ens = append(ens, en)
	}
	t := e.text
	l0, end := t.OffsetToPoint(from).Line, t.OffsetToPoint(to)
	if end.Col == 0 && to > from {
		end.Line--
	}
	a, b := t.LineStart(l0), t.LineEnd(max(l0, end.Line))
	own := false // the person's own edit changed the lines: what it brought in counts as seen (front's ruling on R84 per view)
	for _, en := range slices.Backward(ens) {
		tb, _ := en.Inverse.Apply(t)
		la, lb, kept := linesBack(en.Inverse, t, tb, a, b) // the one mapping, as lineSince's
		changed := !kept
		if (en.Actor != Human || e.Doc != nil && e.Doc.FromDisk(en.Rev)) && changed { // a reload is Human for undo, not the person's for seeing
			return 0, false
		}
		own = own || changed
		t, a, b = tb, la, lb
	}
	painted := func(ln int) bool { // rows 1: any row of it (a click), 2: a whole one
		return slices.ContainsFunc(e.aimLines, func(pl PaintedLine) bool {
			// a grid row drawn wholly in view was seen as a line, though none of its bytes count as seen (mdtable.go)
			grid := pl.Grid && pl.Y >= e.bandBottom() && pl.Y+pl.RowH*float32(pl.Rows) <= e.viewH()
			return pl.Line == ln && (rows == 1 || pl.R0 <= pl.R1 || grid)
		})
	}
	first, last := t.OffsetToPoint(a).Line, t.OffsetToPoint(b).Line
	for ln := first; rows > 0 && !own && ln <= last; ln++ {
		if !painted(ln) {
			return 0, false
		}
	}
	if own && rows > 0 { // his edits count as seen for the lines they touch only (R90(1)); every other line was painted
		spans := e.ownSpans(ens)
		cur, at := e.text, e.aimSnap.Text()
		for ln := l0; ln <= max(l0, end.Line); ln++ {
			ls, le := cur.LineStart(ln), cur.LineEnd(ln)
			if slices.ContainsFunc(spans, func(sp [2]int) bool { return sp[0] <= le && sp[1] >= ls }) {
				continue
			}
			p := ls
			for _, en := range slices.Backward(ens) {
				p, _ = en.Inverse.MapPos(p, rope.Left, change.Simple)
			}
			if !painted(at.OffsetToPoint(min(p, at.Len())).Line) {
				return 0, false
			}
		}
	}
	if own && rows > 0 && !slices.ContainsFunc(e.aimLines, func(pl PaintedLine) bool { return pl.Line >= first && pl.Line <= last && painted(pl.Line) }) {
		return 0, false // none of them was in this view's frame
	}
	return first, true
}

// SeenRange reports whether the latest frame showed [from, to) of the
// current text, on one line: its line unchanged since, whoever edited (the
// person's own edit too: what it moved was not painted where it is now);
// the rows of the range painted whole; and, across, its start painted and
// from there as much of it as fits (all of it, or the view's width less the
// margin a jump keeps at its left: a range wider than that is shown from
// its start). Unlike SeenAsIs it is about the range, not its lines (find's
// replace: a match 40,000 columns right of a painted line's start is not
// seen; a 90-character path in a narrower pane is, once its start is).
func (e *Editor) SeenRange(from, to int) bool { return e.seenRange(from, to, false) }

// seenRange is the one column truth (SeenRange, allSeen): [from, to) on
// one line, the line unchanged since the latest frame, its rows painted
// whole and its start column inside the view's sides; whole: its end too
// (every column of it painted), else from its start as much as fits.
// lineSince maps the lines [a, b] of the current text (a a line's start,
// b a line's end, before its break) back to revision rev, deciding by the
// end state's bytes: all edits since composed into one (edits that cancel
// out cancel), the lines must still be whole lines there with the same
// bytes, line breaks included (CRLF to LF is a change). Lines put or cut
// around them only move them. No byte is copied (sameBytes)
// (seenRange: R84's comment keys).
func (e *Editor) lineSince(rev buffer.Rev, a, b int) (int, int, bool) {
	var ens []buffer.Entry
	for en := range e.snap.Entries(rev) {
		ens = append(ens, en)
	}
	if len(ens) == 0 {
		return a, b, true
	}
	inv := ens[len(ens)-1].Inverse // from now back to rev, newest first
	for i := len(ens) - 2; i >= 0; i-- {
		inv = inv.Compose(ens[i].Inverse)
	}
	old, _ := inv.Apply(e.text)
	wa, wb, ok := linesBack(inv, e.text, old, a, b)
	if !ok {
		return 0, 0, false
	}
	return wa, wb, true
}

// linesBack is the one mapping of lines back through edits (seenLines, an
// edit at a time; lineSince, composed): the lines [a, b] of t (a a line's
// start, b a line's end) in old, the text before inv's edits. Their start
// maps after text put before them and their end before text put after
// them, so lines cut or put around them only move them; kept is whether
// they are still whole lines there, as many, with the same bytes and
// breaks, and existed then (lineExisted). la, lb are the lines' bounds in
// old either way (a walk back goes on from them).
func linesBack(inv change.Set, t, old rope.Rope, a, b int) (la, lb int, kept bool) {
	wa, _ := inv.MapPos(a, rope.Right, change.Simple)
	wb, _ := inv.MapPos(b, rope.Left, change.Simple)
	wa, wb = min(wa, old.Len()), min(max(wa, wb), old.Len())
	l0, l1 := old.OffsetToPoint(wa).Line, old.OffsetToPoint(wb).Line
	la, lb = old.LineStart(l0), old.LineEnd(l1)
	n0, n1 := t.OffsetToPoint(a).Line, t.OffsetToPoint(b).Line
	kept = la == wa && lb == wb && l1-l0 == n1-n0 && lineExisted(inv, t, a, b) &&
		sameBytes(t, a, lineNext(t, n1), old, wa, lineNext(old, l1)) // bytes and breaks
	return la, lb, kept
}

// lineExisted reports whether each line of [a, b] of t was in the text
// before inv's edits (inv: from t back to before), not put in by them
// (R93, R84: a line no frame painted is never seen, whatever its bytes): its
// bytes, its break included (from its start to the next line's), map back
// to more than one point. A line put in, text or empty, a copy of a
// painted one or not, maps onto a point; one that was there keeps its
// break, whatever is put or cut beside it.
func lineExisted(inv change.Set, t rope.Rope, a, b int) bool {
	for ln := t.OffsetToPoint(a).Line; ln <= t.OffsetToPoint(b).Line; ln++ {
		ls, next := t.LineStart(ln), lineNext(t, ln)
		if next == ls {
			continue // the empty last line, after the last break: nothing to map
		}
		x, _ := inv.MapPos(ls, rope.Right, change.Simple)
		y, _ := inv.MapPos(next, rope.Left, change.Simple)
		if y <= x {
			return false
		}
		if t.LineEnd(ln) == ls && ln > 0 && t.LineEnd(ln-1) == t.LineStart(ln-1) && slices.ContainsFunc(inv.Edits(), func(ed change.Replace) bool {
			return ed.Start <= t.LineStart(ln-1) && ed.End == ls // (in t: what was put there)
		}) {
			return false // an empty line under empty lines put just above it: nothing tells which of them was painted
		}
	}
	return true
}

// lineNext is where the line after ln starts (its break's end), or the end.
func lineNext(r rope.Rope, ln int) int {
	if ln+1 < r.LineCount() {
		return r.LineStart(ln + 1)
	}
	return r.Len()
}

// sameBytes reports whether x[xa:xb] and y[ya:yb] hold the same bytes,
// chunk by chunk, copying nothing.
func sameBytes(x rope.Rope, xa, xb int, y rope.Rope, ya, yb int) bool {
	if xb-xa != yb-ya {
		return false
	}
	next, stop := iter.Pull(y.Chunks(ya, yb))
	defer stop()
	var cur string
	for c := range x.Chunks(xa, xb) {
		for len(c) > 0 {
			if cur == "" {
				var ok bool
				if cur, ok = next(); !ok {
					return false
				}
				continue
			}
			k := min(len(c), len(cur))
			if c[:k] != cur[:k] {
				return false
			}
			c, cur = c[k:], cur[k:]
		}
	}
	return true
}

func (e *Editor) seenRange(from, to int, whole bool) bool {
	if e.aimSnap == nil || from > to || to > e.text.Len() {
		return false
	}
	t := e.text
	p0, p1 := t.OffsetToPoint(from), t.OffsetToPoint(to)
	if p0.Line != p1.Line {
		return false
	}
	a, _, ok := e.lineSince(e.aimSnap.Rev(), t.LineStart(p0.Line), t.LineEnd(p0.Line))
	if !ok {
		return false
	}
	line := e.aimSnap.Text().OffsetToPoint(a).Line
	k := slices.IndexFunc(e.aimLines, func(pl PaintedLine) bool { return pl.Line == line })
	if k < 0 || e.aimLines[k].R0 > e.aimLines[k].R1 {
		return false
	}
	pl := e.aimLines[k]
	// the bytes painted, as painted (PaintedLine.SeenFrom..SeenTo, SeenMore): never
	// the line's rows or x as laid out now, which a restyle or rewrap since
	// moves without painting (a fence opened above, R90)
	c0, c1 := p0.Col, p1.Col
	if pl.seenSpan(c0, c1) {
		return true
	}
	if _, ok := pl.seenStart(c0); !ok || whole || e.wrapW > 0 {
		return false
	}
	// not wrapped, wider than what was shown: replace's "its start, and
	// from there as much as fits" (the view less the jump's left margin)
	l := e.ln(p0.Line)
	r0, x0 := l.caretRX(p0.Col, false)
	r1, x1 := l.caretRX(p1.Col, to > from)
	if r0 != r1 || x0 < e.aimX[0] || x0 > e.aimX[1] {
		return false
	}
	// a pixel of slack: Frame rounds scrollX to a device pixel, so the
	// start a jump put at the margin lands up to that much right of it
	// (a font advance of 7.4 px; independent review, keys-replace2)
	fits := min(x1-x0, e.aimX[1]-e.aimX[0]-e.aimX[2])
	return min(x1, e.aimX[1])-x0 >= fits-1
}
