package view

import (
	"slices"
	"sort"
	"strconv"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/decor"
	"github.com/somefunprojects/kaagaz/view/syntax"
)

// markOpts is what a pane adds to the gutter and to the colours.
type markOpts struct {
	// Marks, if set, is asked once a frame for the gutter marks of the
	// bytes [from, to) of the snapshot being painted (comments). Like
	// Decor, nothing of it is kept across a frame but where the marks were
	// drawn, for MarkAt.
	Marks func(snap *buffer.Snapshot, from, to int) []decor.Mark
	// Syntax, if set, supplies token colours (view/syntax). Lines it has no
	// current tokens for keep the per-line stand-in (HighlightLine).
	Syntax *syntax.Service

	// OnComment, if set, gives the view the comment button in its gutter
	// (commentbutton.go, R47.7): it is told the range to comment on.
	OnComment CommentHandler
	// CommentReady, if set, says whether the pane takes a comment now; the
	// button is not shown while it does not (a comment box already open).
	CommentReady func() bool

	drawn []drawnMark // the marks of the last frame, in view coordinates
	lanes []int       // the bar lane of each mark of the frame (rangeLanes); -1: no bar
	btn   commentButton
}

// drawnMark is the one mark a line (or a row block's row) shows for all
// the marks on it: ids are theirs, in the order the pane gave them.
type drawnMark struct {
	ids []string
	r   port.Rect // its target: a press there is a press on this mark
	x   float32   // the centre of the mark itself
}

// frameMarks asks the pane for the marks of the lines in view. The pane
// may give marks whose line is above the view: their range's bar shows on
// the lines in view (paintRangeBars), and they draw no mark.
func (e *Editor) frameMarks(lrs []lineRef) []decor.Mark {
	e.drawn = e.drawn[:0]
	e.lanes = e.lanes[:0]
	if e.Marks == nil || len(lrs) == 0 || e.NoGutter {
		return nil
	}
	last := lrs[len(lrs)-1]
	marks := e.Marks(e.snap, lrs[0].ls, last.ls+last.n)
	e.lanes = rangeLanes(e, marks, e.lanes)
	return marks
}

// barLanes is how many bars side by side the comment cell has room for,
// left of a mark: a third overlapping range shares the first's lane (it
// is still reached through its own mark).
const barLanes = 2

// rangeLanes gives each mark whose range runs over more than one line a
// lane for its bar: the first lane no range still running uses. Marks of
// the same range share one. The others get -1.
func rangeLanes(e *Editor, marks []decor.Mark, lanes []int) []int {
	type run struct{ from, to, lane int }
	var runs []run
	idx := make([]int, 0, len(marks))
	for i := range marks {
		if m := &marks[i]; m.Block == 0 && e.multiLine(m) {
			idx = append(idx, i)
		}
	}
	sort.SliceStable(idx, func(a, b int) bool { return marks[idx[a]].From < marks[idx[b]].From })
	lanes = slices.Grow(lanes[:0], len(marks))[:len(marks)]
	for i := range lanes {
		lanes[i] = -1
	}
	for _, i := range idx {
		m := &marks[i]
		lane := -1
		used := [barLanes]bool{}
		for _, r := range runs {
			if r.from == m.From && r.to == m.To {
				lane = r.lane
				break
			}
			if r.to > m.From {
				used[r.lane] = true
			}
		}
		if lane < 0 {
			lane = 0
			for lane < barLanes-1 && used[lane] {
				lane++
			}
			if used[lane] {
				lane = len(runs) % barLanes
			}
			runs = append(runs, run{m.From, m.To, lane})
		}
		lanes[i] = lane
	}
	return lanes
}

// multiLine reports whether the range of a line's mark runs past its line
// (one that ends with the line break of its line does not).
func (e *Editor) multiLine(m *decor.Mark) bool {
	if e.snap == nil || m.To <= m.From {
		return false
	}
	t := e.snap.Text()
	if m.From < 0 || m.From > t.Len() {
		return false
	}
	// the line ends where the next begins: after its line break, of one
	// byte or two ("\r\n")
	end, line := t.Len(), t.OffsetToPoint(m.From).Line
	if line+1 < t.LineCount() {
		end = t.LineStart(line + 1)
	}
	return m.To > end
}

// paintRangeBars draws, beside the rows [top, bot) of the line [ls, le],
// a thin bar for each range of more than one line that has the line among
// its lines, in the range's lane at the comment cell's left edge, so that
// a range reads as one thing down its lines.
func (e *Editor) paintRangeBars(c port.Canvas, marks []decor.Mark, ls, le int, top, bot float32) {
	for i := range marks {
		m := &marks[i]
		if i >= len(e.lanes) || e.lanes[i] < 0 || m.From > le || m.To <= ls {
			continue
		}
		x0, x1 := barX(e.lineH, e.lanes[i])
		c.Fill(port.R(x0, top, x1, bot), m.Color)
	}
}

// barX is the left and right edge of a bar lane in a comment cell of a
// row h high.
func barX(h float32, lane int) (float32, float32) {
	w := max(2, h*0.1)
	x := 1 + float32(lane)*(w+1)
	return x, x + w
}

// lineHasMarks reports whether a mark's range begins on the line [ls, le].
func lineHasMarks(marks []decor.Mark, ls, le int) bool {
	for i := range marks {
		if m := &marks[i]; m.Block == 0 && m.From >= ls && m.From <= le {
			return true
		}
	}
	return false
}

// paintMarks draws the marks whose range begins on the line [ls, le], at
// row top, in the comment cell (editor.go), which is there whether or not
// a line has marks: a mark never moves the text. withBtn says the comment
// button shows on the line too: the marks keep the cell's left half.
//
// A line shows one mark however many comments begin on it, with their
// count beside it when there are several; its target is its whole part of
// the cell (a touch target), and a press on it is about all of them
// (MarkGroup): the pane opens them together.
func (e *Editor) paintMarks(c port.Canvas, marks []decor.Mark, left float32, ls, le int, top, rowH float32, withBtn bool) {
	x0, x1 := left, e.commentW() // left: beside an expand control, the cell's right half (expandLeft)
	if withBtn {
		x1 = (x0 + x1) / 2
	}
	e.paintMarksOn(c, marks, func(m *decor.Mark) bool { return m.Block == 0 && m.From >= ls && m.From <= le }, top, rowH, x0, x1, e.Theme.Canvas)
}

// paintMarksOn draws the marks on accepts on one row at top (rowH high), in
// [x0, x1) of the comment cell, on a gutter of colour bg: a line's (paintMarks)
// or a row block's.
func (e *Editor) paintMarksOn(c port.Canvas, marks []decor.Mark, on func(m *decor.Mark) bool, top, rowH, x0, x1 float32, bg port.Color) {
	var rep *decor.Mark
	var ids []string
	active := false
	for i := range marks {
		if m := &marks[i]; on(m) {
			if rep == nil {
				rep = m
			}
			ids = append(ids, m.ID)
			active = active || m.Active
		}
	}
	if rep == nil {
		return
	}
	cy := top + rowH/2
	w := x1 - x0
	cx := x0 + w/2
	if n := len(ids); n == 1 {
		size := min(e.Theme.Space.Mark, w*0.8)
		DrawMark(c, rep.Shape, port.Point{X: e.snapPx(cx), Y: e.snapPx(cy)}, size, rep.Color, active)
	} else {
		// the first comment's mark, smaller, and the count right of it;
		// in half a cell (the button beside it) the count alone
		num := strconv.Itoa(n)
		alone := w < e.commentW() // the count, with no room for the mark
		if n > 9 {
			num, alone = "9+", true
			if w < e.commentW() {
				num = "+" // half a cell holds one character
			}
		}
		var sl *port.ShapedLine
		if e.shaper != nil {
			sl = e.cache.Get(e.shaper, num, e.Font)
		}
		tx := x0 + w/2 + 1
		if alone || sl == nil {
			tx = x0 + w/2
			if sl != nil {
				tx -= sl.Width / 2
			}
		} else {
			size := min(e.Theme.Space.Mark*0.75, w*0.4)
			cx = x0 + w*0.3
			DrawMark(c, rep.Shape, port.Point{X: e.snapPx(cx), Y: e.snapPx(cy)}, size, rep.Color, active)
		}
		if sl != nil {
			base := cy + (sl.Metrics.Ascent-sl.Metrics.Descent)/2
			c.Glyphs(sl, 0, len(num), port.Point{X: e.snapPx(tx), Y: base}, rep.Color)
		}
	}
	e.drawn = append(e.drawn, drawnMark{ids: ids, r: port.R(x0, top, x1, top+rowH), x: cx})
}

// MarkAt returns the ID of the gutter mark drawn at p in the last frame: a
// press anywhere in its part of the gutter cell of its line counts.
func (e *Editor) MarkAt(p port.Point) (id string, ok bool) {
	if e.onBand(p) {
		return "", false // under the sticky header (sticky.go)
	}
	for _, d := range e.drawn {
		if p.X >= d.r.Min.X && p.X < d.r.Max.X && p.Y >= d.r.Min.Y && p.Y < d.r.Max.Y {
			return d.ids[0], true
		}
	}
	return "", false
}

// MarkGroup returns the IDs of every mark drawn as one with mark id in the
// last frame (the marks of its line), in the order the pane gave them; id
// alone if it was not drawn.
func (e *Editor) MarkGroup(id string) []string {
	for _, d := range e.drawn {
		if slices.Contains(d.ids, id) {
			return slices.Clone(d.ids)
		}
	}
	return []string{id}
}

// MarkPoint returns a point on the gutter mark id drawn in the last frame.
func (e *Editor) MarkPoint(id string) (port.Point, bool) {
	for _, d := range e.drawn {
		if slices.Contains(d.ids, id) {
			return port.Point{X: d.x, Y: (d.r.Min.Y + d.r.Max.Y) / 2}, true
		}
	}
	return port.Point{}, false
}

// ---------------------------------------------------------------- token colours

// frameTok is the token colours of one frame: the newest finished scan of
// the buffer, and how the text has moved since it (note 12, section 6).
type frameTok struct {
	on  bool
	tok syntax.Tokens
	// The scan is of an older revision: starts and ends are the ranges, in
	// the painted text, that the edits since inserted (ascending), and
	// shift[i] is what to add to an offset after edit i to get the scan's.
	stale  bool
	starts []int
	ends   []int
	shift  []int
}

var classStyle = [...]Style{
	syntax.Plain: StyleText, syntax.Keyword: StyleKeyword, syntax.String: StyleString,
	syntax.Comment: StyleComment, syntax.Number: StyleNumber, syntax.Punct: StylePunct, syntax.Name: StyleText,
	syntax.Type: StyleType, syntax.Func: StyleFunc, syntax.Field: StyleField,
}

// frameTokens takes the newest tokens. It never waits for a scan (I24).
func (e *Editor) frameTokens() (ft frameTok) {
	if e.Syntax == nil || e.Doc == nil {
		return ft
	}
	tok := e.Syntax.Tokens(e.Doc.Buf, e.Doc.Path)
	if tok == nil || tok.Rev() > e.rev {
		return ft
	}
	ft.tok, ft.on = tok, true
	if tok.Rev() == e.rev {
		return ft
	}
	cs, err := e.snap.ChangesSince(tok.Rev())
	if err != nil {
		return frameTok{}
	}
	ft.stale = true
	ft.fill(cs)
	return ft
}

func (ft *frameTok) fill(cs change.Set) {
	d := 0
	for _, ed := range cs.Edits() {
		ft.starts = append(ft.starts, ed.Start+d)
		ft.ends = append(ft.ends, ed.Start+d+len(ed.Text))
		d += len(ed.Text) - (ed.End - ed.Start)
		ft.shift = append(ft.shift, -d)
	}
}

// lineShift returns what to add to offsets of the line [ls, le] of the
// painted text to get offsets of the scan, or false if an edit since the
// scan touched the line.
func (ft *frameTok) lineShift(ls, le int) (int, bool) {
	if !ft.stale {
		return 0, true
	}
	i := sort.SearchInts(ft.ends, ls) // the first edit ending at or after the line's start
	if i < len(ft.starts) && ft.starts[i] <= le {
		return 0, false
	}
	if i == 0 {
		return 0, true
	}
	return ft.shift[i-1], true
}

// glyphs paints columns [a, b) of the run r of the line [ls, le] with the
// tokens' colours; lb is the offset of the layout's column 0. It reports
// false if the line has no current tokens.
func (ft *frameTok) glyphs(e *Editor, c port.Canvas, r Run, ls, le, lb, a, b int, at port.Point) bool {
	sh, ok := ft.lineShift(ls, le)
	if !ok {
		return false
	}
	p := a
	draw := func(from, to int, st Style) {
		if from < to {
			c.Glyphs(r.Shaped, from-r.Base, to-r.Base, at, e.Theme.Style(st))
		}
	}
	ft.tok.Spans(lb+a+sh, lb+b+sh, func(sp syntax.Span) {
		from, to := max(a, sp.From-sh-lb), min(b, sp.To-sh-lb)
		if from >= to || from < p {
			return
		}
		draw(p, from, StyleText)
		st := StyleText
		if int(sp.Class) < len(classStyle) {
			st = classStyle[sp.Class]
		}
		draw(from, to, st)
		p = to
	})
	draw(p, b, StyleText)
	return true
}
