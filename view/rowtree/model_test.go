package rowtree

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"testing"
)

// model is the obvious implementation: one record per line, every query a
// linear scan. The tree must agree with it on everything. It keeps heights
// as the caller gave them and rounds them to the tree's grid of 1/64 px
// when it lays out; sums of such numbers are exact in float64, so the
// comparison is with ==.
type model struct {
	lines []mLine
	def   float64
	// Blocks while there are no lines.
	homeAbove, homeBelow []mBlock
	lastID               BlockID
}

type mLine struct {
	rows         int
	h            float64 // 0 = default
	depth        int
	above, below []mBlock
}

type mBlock struct {
	id    BlockID
	order int
	h     float64
}

func newModel(lines int, def float64) *model {
	m := &model{def: def, lines: make([]mLine, lines)}
	for i := range m.lines {
		m.lines[i].rows = 1
	}
	return m
}

func (m *model) clone() *model {
	c := *m
	c.lines = slices.Clone(m.lines)
	for i := range c.lines {
		c.lines[i].above = slices.Clone(c.lines[i].above)
		c.lines[i].below = slices.Clone(c.lines[i].below)
	}
	c.homeAbove, c.homeBelow = slices.Clone(m.homeAbove), slices.Clone(m.homeBelow)
	return &c
}

func sortBlocks(bs []mBlock) []mBlock {
	slices.SortFunc(bs, func(a, b mBlock) int {
		return cmp.Or(cmp.Compare(a.order, b.order), cmp.Compare(a.id, b.id))
	})
	return bs
}

// valid reports whether the model keeps the rule about fold headers: no
// hidden line directly follows a visible line that has no rows. An edit
// that would break it is refused and changes nothing.
func (m *model) valid() bool {
	for i := 1; i < len(m.lines); i++ {
		if up := m.lines[i-1]; m.lines[i].depth > 0 && up.depth == 0 && up.rows == 0 {
			return false
		}
	}
	return true
}

// hasRow reports whether line has a wrap row row.
func (m *model) hasRow(line, row int) bool {
	return line >= 0 && line < len(m.lines) && m.lines[line].depth == 0 && row >= 0 && row < m.lines[line].rows
}

// rowBeside is what Exact.RowAt answers for the place p of At: p's own row,
// and for a place in a block on a line without rows the last row above it,
// else the first below, else 0, 0.
func (m *model) rowBeside(p Pos) [2]int {
	if p.Block == 0 || m.hasRow(p.Line, 0) {
		return [2]int{p.Line, p.Row}
	}
	for i := p.Line - 1; i >= 0; i-- {
		if m.hasRow(i, 0) {
			return [2]int{i, m.lines[i].rows - 1}
		}
	}
	for i := p.Line; i < len(m.lines); i++ {
		if m.hasRow(i, 0) {
			return [2]int{i, 0}
		}
	}
	return [2]int{0, 0}
}

// splice reports whether the new lines have no rows.
func (m *model) splice(at, del, ins int) (rowless bool) {
	var above, below []mBlock
	visibleRemoved := false
	for _, l := range m.lines[at : at+del] {
		above = append(above, l.above...)
		below = append(below, l.below...)
		visibleRemoved = visibleRemoved || l.depth == 0
	}
	if len(m.lines) == 0 {
		above, below = m.homeAbove, m.homeBelow
		m.homeAbove, m.homeBelow = nil, nil
	}
	rest := at + del
	depth := 0
	if visibleRemoved && rest < len(m.lines) && m.lines[rest].depth > 0 {
		for i := rest; i < len(m.lines) && m.lines[i].depth > 0; i++ {
			m.lines[i].depth = 0
		}
	} else if at > 0 && rest < len(m.lines) {
		depth = min(m.lines[at-1].depth, m.lines[rest].depth)
	}
	// New lines between two lines without rows have none either.
	rows := 1
	if at > 0 && rest < len(m.lines) && m.lines[at-1].rows == 0 && m.lines[rest].rows == 0 {
		rows = 0
	}
	rowless = rows == 0 && ins > 0
	fresh := make([]mLine, ins)
	for i := range fresh {
		fresh[i] = mLine{rows: rows, depth: depth}
	}
	m.lines = slices.Replace(m.lines, at, at+del, fresh...)
	if len(m.lines) == 0 {
		m.homeAbove = sortBlocks(append(m.homeAbove, above...))
		m.homeBelow = sortBlocks(append(m.homeBelow, below...))
		return rowless
	}
	// Blocks stay at the gap. At an end of the window there is a line on
	// one side of it only, and that line takes them all.
	switch {
	case at == len(m.lines):
		above, below = nil, append(below, above...)
	case at+ins == 0:
		above, below = append(above, below...), nil
	}
	if len(above) > 0 {
		m.lines[at].above = sortBlocks(append(m.lines[at].above, above...))
	}
	if len(below) > 0 {
		m.lines[at+ins-1].below = sortBlocks(append(m.lines[at+ins-1].below, below...))
	}
	return rowless
}

func (m *model) fold(first, last, by int) {
	for i := first + 1; i <= last; i++ {
		m.lines[i].depth = clamp(m.lines[i].depth+by, 0, 65535)
	}
}

func (m *model) hiddenRange(line int) (first, last int, ok bool) {
	if line < 0 || line >= len(m.lines) || m.lines[line].depth == 0 {
		return 0, 0, false
	}
	first, last = line, line
	for m.lines[first-1].depth > 0 {
		first--
	}
	for last+1 < len(m.lines) && m.lines[last+1].depth > 0 {
		last++
	}
	return first, last, true
}

func (m *model) unhide(line int) {
	if first, last, ok := m.hiddenRange(line); ok {
		for i := first; i <= last; i++ {
			m.lines[i].depth = 0
		}
	}
}

func (m *model) side(line int, side Side) *[]mBlock {
	if side == Above {
		return &m.lines[line].above
	}
	return &m.lines[line].below
}

func (m *model) addBlock(line int, side Side, order int, h float64) BlockID {
	m.lastID++
	s := m.side(line, side)
	*s = sortBlocks(append(*s, mBlock{m.lastID, order, h}))
	return m.lastID
}

// find returns the list holding block id and its index there.
func (m *model) find(id BlockID) (*[]mBlock, int) {
	lists := []*[]mBlock{&m.homeAbove, &m.homeBelow}
	for i := range m.lines {
		lists = append(lists, &m.lines[i].above, &m.lines[i].below)
	}
	for _, l := range lists {
		if i := slices.IndexFunc(*l, func(b mBlock) bool { return b.id == id }); i >= 0 {
			return l, i
		}
	}
	return nil, 0
}

func (m *model) removeBlock(id BlockID) (mBlock, bool) {
	l, i := m.find(id)
	if l == nil {
		return mBlock{}, false
	}
	b := (*l)[i]
	*l = slices.Delete(*l, i, i+1)
	return b, true
}

func (m *model) moveBlock(id BlockID, line int, side Side) bool {
	b, ok := m.removeBlock(id)
	if ok {
		s := m.side(line, side)
		*s = sortBlocks(append(*s, b))
	}
	return ok
}

func (m *model) resizeBlock(id BlockID, h float64) bool {
	l, i := m.find(id)
	if l != nil {
		(*l)[i].h = h
	}
	return l != nil
}

// slot is one thing with a vertical extent: a wrap row or a block.
type slot struct {
	line, row int
	block     BlockID
	top, h    float64
}

// layout is the model laid out top to bottom.
type layout struct {
	slots     []slot
	lineTop   []float64
	rowsAbove []int // visible rows above each line
	rowLine   [][2]int
	blocks    []Block
	total     float64
}

func (m *model) layout() layout {
	var l layout
	y := 0.0
	block := func(b mBlock, line int, side Side, hidden bool) {
		h := grid(b.h)
		if hidden {
			h = 0
		}
		l.slots = append(l.slots, slot{line: line, block: b.id, top: y, h: h})
		l.blocks = append(l.blocks, Block{ID: b.id, Line: line, Side: side, Order: b.order, Height: grid(b.h), Top: y, Hidden: hidden})
		y += h
	}
	for _, b := range m.homeAbove {
		block(b, 0, Above, false)
	}
	for _, b := range m.homeBelow {
		block(b, 0, Below, false)
	}
	for i, ln := range m.lines {
		hidden := ln.depth > 0
		for _, b := range ln.above {
			block(b, i, Above, hidden)
		}
		l.lineTop = append(l.lineTop, y)
		l.rowsAbove = append(l.rowsAbove, len(l.rowLine))
		if !hidden {
			h := m.rowHeight(i)
			for r := range ln.rows {
				l.slots = append(l.slots, slot{line: i, row: r, top: y, h: h})
				l.rowLine = append(l.rowLine, [2]int{i, r})
				y += h
			}
		}
		for _, b := range ln.below {
			block(b, i, Below, hidden)
		}
	}
	l.total = y
	return l
}

func (m *model) rowHeight(line int) float64 {
	if h := m.lines[line].h; h != 0 {
		return grid(h)
	}
	return grid(m.def)
}

// grid rounds a height as the tree does.
func grid(h float64) float64 { return toUnits(h).pixels() }

func (l *layout) at(y float64) Pos {
	var hit *slot
	for i := range l.slots {
		if s := &l.slots[i]; s.h > 0 {
			if hit == nil || y >= s.top {
				hit = s
			}
		}
	}
	if hit == nil {
		return Pos{Dy: y}
	}
	return Pos{Line: hit.line, Row: hit.row, Dy: y - hit.top, Block: hit.block}
}

// items is the canonical item sequence for the model, without labels.
func (m *model) items() []item {
	var out []item
	block := func(b mBlock, side Side, hidden bool) {
		out = append(out, item{id: b.id, side: side, order: b.order, h: toUnits(b.h), hidden: hidden})
	}
	for _, b := range m.homeAbove {
		block(b, Above, false)
	}
	for _, b := range m.homeBelow {
		block(b, Below, false)
	}
	for _, ln := range m.lines {
		for _, b := range ln.above {
			block(b, Above, ln.depth > 0)
		}
		run := item{lines: 1, rows: int32(ln.rows), depth: uint16(ln.depth), h: toUnits(ln.h)}
		if k := len(out) - 1; k >= 0 && out[k].sameRun(&run) {
			out[k].lines++
		} else {
			out = append(out, run)
		}
		for _, b := range ln.below {
			block(b, Below, ln.depth > 0)
		}
	}
	return out
}

// agree fails the test unless tree and model give the same answer to
// every query, the tree is exactly the canonical tree for the model's
// content, and its block labels and index are in order.
func agree(tb testing.TB, t Tree, m *model) {
	tb.Helper()
	l := m.layout()
	fail := func(format string, args ...any) {
		tb.Helper()
		tb.Fatalf(format, args...)
	}
	eq := func(got, want any, what ...any) {
		if got != want {
			tb.Helper()
			fail("%s = %v, want %v", fmt.Sprint(what...), got, want)
		}
	}
	n := len(m.lines)
	eq(t.Count(), n, "Count")
	eq(t.Rows(), len(l.rowLine), "Rows")
	eq(t.NumBlocks(), len(l.blocks), "NumBlocks")
	eq(t.TotalHeight(), l.total, "TotalHeight")
	eq(t.Total(), float32(l.total), "Total")
	eq(t.DefaultRowHeight(), grid(m.def), "DefaultRowHeight")
	eq(t.Err(), error(nil), "Err")
	if !m.valid() {
		fail("the model has hidden lines under a line without rows")
	}
	consistent(tb, t)
	x := t.Exact()
	px := func(u Units) float64 { return float64(u) / 64 } // not Px: the division is the definition
	eq(x.Count(), n, "Exact.Count")
	eq(px(x.Total()), l.total, "Exact.Total")

	// Structure: incremental edits give the tree a rebuild would.
	got := t.all()
	last := uint64(0)
	for i := range got {
		if got[i].isBlock() {
			if got[i].label <= last {
				fail("item %d: label %d after %d", i, got[i].label, last)
			}
			last = got[i].label
			if c, b, _, ok := t.seekBlock(got[i].id); !ok || b != got[i] || c.Index() != i {
				fail("block %d not found through the index", got[i].id)
			}
			got[i].label = 0
		}
	}
	if want := m.items(); !slices.Equal(got, want) {
		fail("items:\n got %+v\nwant %+v", got, want)
	}

	for i, ln := range m.lines {
		h := 0.0
		if ln.depth == 0 {
			h = float64(ln.rows) * m.rowHeight(i)
		}
		eq(t.LineTop(i), l.lineTop[i], "LineTop ", i)
		eq(t.Top(i), float32(l.lineTop[i]), "Top ", i)
		eq(t.LineHeight(i), h, "LineHeight ", i)
		eq(t.Height(i), float32(h), "Height ", i)
		eq(t.Line(i), LineInfo{Rows: ln.rows, RowHeight: m.rowHeight(i), Hidden: ln.depth > 0}, "Line ", i)
		eq(px(x.Top(i)), l.lineTop[i], "Exact.Top ", i)
		eq(px(x.Height(i)), h, "Exact.Height ", i)
		eq(x.Rows(i), ln.rows, "Exact.Rows ", i)
		eq(px(x.RowHeight(i)), m.rowHeight(i), "Exact.RowHeight ", i)
		for r := -1; r <= ln.rows; r++ {
			cr := clamp(r, 0, ln.rows-1)
			wantRow, wantTop := l.rowsAbove[i], l.lineTop[i]
			if ln.depth == 0 {
				wantRow += cr
				wantTop += float64(cr) * m.rowHeight(i)
			}
			eq(t.RowOf(i, r), wantRow, "RowOf ", i, r)
			eq(t.RowTop(i, r), wantTop, "RowTop ", i, r)
			eq(px(x.RowTop(i, r)), wantTop, "Exact.RowTop ", i, r)
			eq(t.HasRow(i, r), m.hasRow(i, r), "HasRow ", i, r)
		}
		f1, l1, ok1 := t.HiddenRange(i)
		f2, l2, ok2 := m.hiddenRange(i)
		eq([3]any{f1, l1, ok1}, [3]any{f2, l2, ok2}, "HiddenRange ", i)
	}
	eq(t.LineTop(n), l.total, "LineTop past end")
	eq(t.LineHeight(n), 0.0, "LineHeight past end")
	eq(t.RowOf(n, 0), len(l.rowLine), "RowOf past end")
	for _, i := range []int{-1, n} {
		eq(t.HasRow(i, 0), false, "HasRow ", i)
		eq(px(x.Top(i)), t.LineTop(i), "Exact.Top ", i)
		eq([3]any{x.Height(i), x.Rows(i), px(x.RowHeight(i))}, [3]any{Units(0), 0, grid(m.def)}, "Exact out of range ", i)
	}
	if n > 0 && m.lines[0].depth != 0 {
		fail("line 0 is hidden")
	}

	for r := -1; r <= len(l.rowLine); r++ {
		want := [2]int{}
		if len(l.rowLine) > 0 {
			want = l.rowLine[clamp(r, 0, len(l.rowLine)-1)]
		}
		line, row := t.RowAt(r)
		eq([2]int{line, row}, want, "RowAt ", r)
	}

	for _, want := range l.blocks {
		b, ok := t.Block(want.ID)
		eq(b, want, "Block ", want.ID)
		eq(ok, true, "Block ok ", want.ID)
	}
	if _, ok := t.Block(m.lastID + 1); ok {
		fail("found a block that was never added")
	}
	for _, r := range [][2]int{{0, n - 1}, {-3, n + 3}, {n / 3, n / 2}, {n / 2, n / 2}, {n - 1, n - 1}} {
		var want []Block
		for _, b := range l.blocks {
			if n == 0 || b.Line >= r[0] && b.Line <= r[1] {
				want = append(want, b)
			}
		}
		if got := slices.Collect(t.BlocksOn(r[0], r[1])); !slices.Equal(got, want) {
			fail("BlocksOn(%d, %d):\n got %+v\nwant %+v", r[0], r[1], got, want)
		}
	}

	ys := []float64{-7.5, 0, l.total, l.total + 11}
	for _, s := range l.slots {
		ys = append(ys, s.top, s.top+s.h/2, s.top+s.h-0.125)
	}
	for _, y := range ys {
		p := t.At(y)
		eq(p, l.at(y), "At ", y)
		eq(t.LineAt(float32(y)), l.at(float64(float32(y))).Line, "LineAt ", y)
		eq(t.Y(p), y, "Y of At ", y)

		// The same in whole units.
		u := Units(math.Floor(y * 64))
		want := l.at(px(u))
		line, row := x.RowAt(u)
		wantRow := m.rowBeside(want)
		eq([2]int{line, row}, wantRow, "Exact.RowAt ", u)
		eq(x.LineAt(u), wantRow[0], "Exact.LineAt ", u)
		if rows := t.Rows(); rows > 0 {
			eq(t.HasRow(line, row), true, "Exact.RowAt names a row that exists ", u)
		}
		xp, top, found := x.At(u)
		eq(xp, want, "Exact.At ", u)
		eq(found, l.total > 0, "Exact.At found ", u)
		if found {
			eq(px(top), px(u)-want.Dy, "Exact.At top ", u)
		}

		// An anchor asks for the byte of a row only if there is that row:
		// not of line 0, row 0 when At fell back to it and it is not there.
		exists := p.Block == 0 && m.hasRow(p.Line, p.Row)
		asked := false
		a := t.AnchorAt(y, func(line, row int) (int, bool) {
			asked = true
			if line != p.Line || row != p.Row {
				fail("AnchorAt(%v) asked for row %d, %d of %+v", y, line, row, p)
			}
			return line<<8 | row, true
		})
		eq(a.Pos, p, "AnchorAt ", y)
		eq([2]bool{asked, a.HasRowStart}, [2]bool{exists, exists}, "AnchorAt asked, has row start ", y)
		eq(t.AnchorY(a, func(off int) (int, int, bool) { return off >> 8, off & 255, true }), t.Y(p), "AnchorY ", y)
		eq(t.AnchorY(a, nil), t.Y(p), "AnchorY without rowOf ", y)
	}
}

// refused panics unless u is what an edit of t returns when it is refused
// for the reason want: t itself, with the error on it.
func refused(t, u Tree, want error) {
	if err := u.Err(); !errors.Is(err, want) {
		panic(fmt.Sprintf("edit should be refused with %q, Err is %v", want, err))
	}
	var ee *EditError
	if !errors.As(u.Err(), &ee) || ee.Op == "" {
		panic(fmt.Sprintf("Err %v is not an *EditError with an Op", u.Err()))
	}
	if !slices.Equal(u.all(), t.all()) || u.rowH != t.rowH || u.lastID != t.lastID || u.NumBlocks() != t.NumBlocks() {
		panic(fmt.Sprintf("a refused edit changed the tree: %v", u.Err()))
	}
}

// consistent checks what must hold of any tree, whatever is in it: the
// queries agree with each other exactly, and none of their answers depends
// on how the tree is shaped.
func consistent(tb testing.TB, t Tree) {
	tb.Helper()
	n := t.Count()
	other := reshaped(t)
	if got, want := other.TotalHeight(), t.TotalHeight(); got != want {
		tb.Fatalf("TotalHeight %v, but %v in a tree of another shape", want, got)
	}
	// The limit, inside which the float64 answers are the unit answers.
	x := t.Exact()
	if tot := x.Total(); tot < 0 || tot > maxTotal || float64(tot) != t.TotalHeight()*64 {
		tb.Fatalf("total of %d units, TotalHeight %v", tot, t.TotalHeight())
	}
	// No hidden line under a visible line without rows, and none at the top.
	var up *item
	for _, it := range t.all() {
		if it.isBlock() {
			continue
		}
		if it.depth > 0 && (up == nil || up.depth == 0 && up.rows == 0) {
			tb.Fatalf("hidden lines without a header that has a row: %+v after %+v", it, up)
		}
		up = &it
	}
	bottom := 0.0 // of everything above the line
	for i := range n {
		top, h := t.LineTop(i), t.LineHeight(i)
		if float64(x.Top(i)) != top*64 || float64(x.Height(i)) != h*64 {
			tb.Fatalf("line %d: top %v, height %v, but %d and %d units", i, top, h, x.Top(i), x.Height(i))
		}
		if top < bottom {
			tb.Fatalf("LineTop(%d) = %v is above the bottom of line %d at %v", i, top, i-1, bottom)
		}
		bottom = top + h
		if got := other.LineTop(i); got != top {
			tb.Fatalf("LineTop(%d) = %v, but %v in a tree of another shape", i, top, got)
		}
		if h == 0 {
			continue
		}
		info := t.Line(i)
		if h != float64(info.Rows)*info.RowHeight {
			tb.Fatalf("LineHeight(%d) = %v with %d rows of %v", i, h, info.Rows, info.RowHeight)
		}
		for r := range info.Rows {
			y := t.RowTop(i, r)
			if y != top+float64(r)*info.RowHeight {
				tb.Fatalf("RowTop(%d, %d) = %v", i, r, y)
			}
			if got, want := t.At(y), (Pos{Line: i, Row: r}); got != want {
				tb.Fatalf("At(RowTop(%d, %d)) = %+v", i, r, got)
			}
			// Anywhere inside the row is the row, down to its last 1/64 px.
			for _, dy := range []float64{1.0 / 128, info.RowHeight / 2, info.RowHeight - 1.0/64} {
				p := t.At(y + dy)
				if p.Line != i || p.Row != r || p.Block != 0 || p.Dy != dy {
					tb.Fatalf("At(RowTop(%d, %d) + %v) = %+v", i, r, dy, p)
				}
				if q := other.At(y + dy); q != p {
					tb.Fatalf("At(%v) = %+v, but %+v in a tree of another shape", y+dy, p, q)
				}
			}
			if line, row := t.RowAt(t.RowOf(i, r)); line != i || row != r {
				tb.Fatalf("RowAt(RowOf(%d, %d)) = %d, %d", i, r, line, row)
			}
		}
	}
	if total := t.TotalHeight(); n > 0 && bottom > total {
		tb.Fatalf("line %d ends at %v, below the total %v", n-1, bottom, total)
	}
	for b := range t.BlocksOn(0, n) {
		if got, _ := other.Block(b.ID); got != b {
			tb.Fatalf("block %+v, but %+v in a tree of another shape", b, got)
		}
		if b.Hidden || b.Height == 0 {
			continue
		}
		if got, want := t.At(b.Top), (Pos{Line: b.Line, Block: b.ID}); got != want {
			tb.Fatalf("At(Top of block %d) = %+v, want %+v", b.ID, got, want)
		}
		if got, want := t.At(b.Top+b.Height-1.0/64), (Pos{Line: b.Line, Block: b.ID, Dy: b.Height - 1.0/64}); got != want {
			tb.Fatalf("At(bottom of block %d) = %+v, want %+v", b.ID, got, want)
		}
	}
}

// reshaped returns a tree with the content of t in differently shaped
// nodes: every run is cut into pieces of a few lines, and the items go in
// one at a time, back to front. It is not canonical and must not be
// edited, but every query must answer as t does.
func reshaped(t Tree) Tree {
	var pieces []item
	for _, it := range t.all() {
		for k := 1; !it.isBlock() && it.lines > k && len(pieces) < 4096; k++ {
			piece := it
			piece.lines, it.lines = k, it.lines-k
			pieces = append(pieces, piece)
		}
		pieces = append(pieces, it)
	}
	out := t
	out.items = items{}
	for i := len(pieces) - 1; i >= 0; i-- {
		out.items = out.items.Splice(0, 0, pieces[i])
	}
	return out
}
