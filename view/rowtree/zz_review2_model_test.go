package rowtree

// Second independent review: a naive slice-of-lines model written from the
// package comment only, compared with the tree after every random
// operation. Unlike the first-round driver it uses zero-row lines, SetWraps
// over ranges, sub-unit heights and the anchors.
//
// ADJUDICATED by review 3 (ruling R11 and this reviewer's own failing tests
// TestZZReview2AnchorAtAsksForMissingRow, TestZZReview2FoldHeaderWithoutRows
// and TestZZReview2SpliceInsideZeroRowRange). The model asserted three
// things those tests report as bugs; the model was wrong, not the tree.
// Changed, each marked "review 3" below:
//  1. fresh lines between two lines without rows have no rows (z2model.splice);
//  2. an edit that would leave hidden lines under a visible line without
//     rows must be REFUSED: Err is an *EditError wrapping ErrHeaderRows, not
//     OutOfStep, and the returned tree is item for item the tree before
//     (z2try, z2refused); half the time the test goes on with the refused
//     tree, whose Err must then stay set while it keeps taking edits;
//  3. AnchorAt may ask rowStart only about a row that exists, and must ask
//     about every text row that does (z2check); the Z2_STRICT_ANCHOR switch
//     is gone, it is always strict.
// Added: Err is checked after every operation, the Exact (Units) queries are
// compared with the model, and the model itself may never be headless.

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"sort"
	"strconv"
	"testing"
)

type z2blk struct {
	id    BlockID
	order int
	h     int64 // units
	side  Side
}

type z2line struct {
	uid   int
	rows  int
	h     int64 // 0 = default
	depth int
	above []z2blk
	below []z2blk
}

type z2model struct {
	def    int64
	ls     []z2line
	loose  []z2blk // blocks while there are no lines
	nextID BlockID
	uid    int
	// review 3: refusals counts refused edits; sticky is set once the test
	// went on with a refused tree, whose Err must then never clear.
	refusals int
	sticky   bool
}

// z2headless: hidden lines under a visible line without rows (review 3).
func z2headless(ls []z2line) bool {
	for i := 1; i < len(ls); i++ {
		if ls[i].depth > 0 && ls[i-1].depth == 0 && ls[i-1].rows == 0 {
			return true
		}
	}
	return false
}

// z2refused panics (z2run reports it) unless next is old, refused for a
// header without rows: "A refused edit returns the tree it was applied to,
// unchanged but for Err" (package comment, Errors).
func z2refused(old, next Tree, op string) {
	var ee *EditError
	if !errors.As(next.Err(), &ee) || !errors.Is(next.Err(), ErrHeaderRows) || ee.OutOfStep {
		panic(fmt.Sprintf("%s leaves hidden lines under a line without rows; want ErrHeaderRows, not out of step; Err = %v", op, next.Err()))
	}
	if old.Err() == nil && ee.Op != op {
		panic(fmt.Sprintf("%s refused, but EditError.Op = %q", op, ee.Op))
	}
	if !slices.Equal(old.all(), next.all()) || old.rowH != next.rowH || old.lastID != next.lastID || old.NumBlocks() != next.NumBlocks() {
		panic(fmt.Sprintf("%s refused, but the tree changed:\n old %+v\n new %+v", op, old.all(), next.all()))
	}
}

// z2try settles an edit that can break the header rule: cand is the model
// after it, next the tree after it.
func z2try(rng *rand.Rand, t *Tree, m *z2model, next Tree, cand []z2line, op string) {
	if !z2headless(cand) {
		*t, m.ls = next, cand
		return
	}
	z2refused(*t, next, op)
	m.refusals++
	if rng.IntN(2) == 0 {
		*t, m.sticky = next, true // go on with the refused tree
	}
}

func z2units(h float64) int64 {
	if h >= 1<<30 {
		return 1 << 36
	}
	u := int64(math.Floor(h*64 + 0.5))
	if u == 0 && h > 0 {
		u = 1
	}
	return u
}

func z2sort(b []z2blk) {
	sort.SliceStable(b, func(i, j int) bool {
		if b[i].order != b[j].order {
			return b[i].order < b[j].order
		}
		return b[i].id < b[j].id
	})
}

func (m *z2model) fresh() z2line {
	m.uid++
	return z2line{uid: m.uid, rows: 1}
}

func (m *z2model) splice(at, del, ins int) {
	n := len(m.ls)
	if del == 0 && ins == 0 {
		return
	}
	var orphans []z2blk
	visibleRemoved := false
	for _, l := range m.ls[at : at+del] {
		orphans = append(orphans, l.above...)
		orphans = append(orphans, l.below...)
		if l.depth == 0 {
			visibleRemoved = true
		}
	}
	if n == 0 {
		orphans, m.loose = m.loose, nil
	}
	above, below := 0, 0
	if at > 0 {
		above = m.ls[at-1].depth
	}
	if at+del < n {
		below = m.ls[at+del].depth
	}
	headerLost := visibleRemoved && below > 0
	d := 0
	if !headerLost {
		d = min(above, below)
	}
	// review 3: "The new lines have one row at the default height, unless
	// the lines on both sides of them have no rows: then they have none
	// either" (package comment, Edits).
	rowless := at > 0 && m.ls[at-1].rows == 0 && at+del < n && m.ls[at+del].rows == 0
	var out []z2line
	out = append(out, m.ls[:at]...)
	for i := 0; i < ins; i++ {
		l := m.fresh()
		l.depth = d
		if rowless {
			l.rows = 0
		}
		out = append(out, l)
	}
	out = append(out, m.ls[at+del:]...)
	m.ls = out
	left := len(out)
	if left == 0 {
		var a, b []z2blk
		for _, o := range orphans {
			if o.side == Above {
				a = append(a, o)
			} else {
				b = append(b, o)
			}
		}
		z2sort(a)
		z2sort(b)
		m.loose = append(a, b...)
		return
	}
	for _, o := range orphans {
		switch {
		case at == left:
			o.side = Below
		case at+ins == 0:
			o.side = Above
		}
		if o.side == Above {
			m.ls[at].above = append(append([]z2blk(nil), m.ls[at].above...), o)
			z2sort(m.ls[at].above)
		} else {
			m.ls[at+ins-1].below = append(append([]z2blk(nil), m.ls[at+ins-1].below...), o)
			z2sort(m.ls[at+ins-1].below)
		}
	}
	if headerLost {
		for i := at + ins; i < left && m.ls[i].depth > 0; i++ {
			m.ls[i].depth = 0
		}
	}
}

func (m *z2model) hiddenRange(line int) (int, int, bool) {
	if line < 0 || line >= len(m.ls) || m.ls[line].depth == 0 {
		return 0, 0, false
	}
	a, b := line, line
	for a > 0 && m.ls[a-1].depth > 0 {
		a--
	}
	for b+1 < len(m.ls) && m.ls[b+1].depth > 0 {
		b++
	}
	return a, b, true
}

// takeBlk removes a block and returns it.
func (m *z2model) lists() []*[]z2blk {
	out := []*[]z2blk{&m.loose}
	for i := range m.ls {
		out = append(out, &m.ls[i].above, &m.ls[i].below)
	}
	return out
}

func (m *z2model) find(id BlockID) (*[]z2blk, int) {
	for _, l := range m.lists() {
		for i, b := range *l {
			if b.id == id {
				return l, i
			}
		}
	}
	return nil, 0
}

func (m *z2model) takeBlk(id BlockID) (z2blk, bool) {
	l, i := m.find(id)
	if l == nil {
		return z2blk{}, false
	}
	b := (*l)[i]
	nl := append([]z2blk(nil), (*l)[:i]...)
	*l = append(nl, (*l)[i+1:]...)
	return b, true
}

func (m *z2model) put(b z2blk, line int, side Side) {
	b.side = side
	l := &m.ls[line].above
	if side == Below {
		l = &m.ls[line].below
	}
	*l = append(append([]z2blk(nil), *l...), b)
	z2sort(*l)
}

// z2ext is one thing in the window, top to bottom.
type z2ext struct {
	top, h int64
	line   int // owner line
	row    int
	blk    *z2blk
	hidden bool
}

type z2layout struct {
	exts     []z2ext // rows with height and all blocks, in order
	lineTop  []int64 // n+1
	rowsPre  []int   // visible rows before line, n+1
	total    int64
	blockTop map[BlockID]z2ext
}

func (m *z2model) rowH(i int) int64 {
	if m.ls[i].h != 0 {
		return m.ls[i].h
	}
	return m.def
}

func (m *z2model) layout() z2layout {
	var L z2layout
	L.blockTop = map[BlockID]z2ext{}
	y := int64(0)
	rows := 0
	blk := func(b *z2blk, line int, hidden bool) {
		h := b.h
		if hidden {
			h = 0
		}
		e := z2ext{top: y, h: h, line: line, blk: b, hidden: hidden}
		L.exts = append(L.exts, e)
		L.blockTop[b.id] = e
		y += h
	}
	for i := range m.loose {
		blk(&m.loose[i], 0, false)
	}
	for i := range m.ls {
		l := &m.ls[i]
		hid := l.depth > 0
		for k := range l.above {
			blk(&l.above[k], i, hid)
		}
		L.lineTop = append(L.lineTop, y)
		L.rowsPre = append(L.rowsPre, rows)
		if !hid {
			for r := 0; r < l.rows; r++ {
				L.exts = append(L.exts, z2ext{top: y, h: m.rowH(i), line: i, row: r})
				y += m.rowH(i)
			}
			rows += l.rows
		}
		for k := range l.below {
			blk(&l.below[k], i, hid)
		}
	}
	L.lineTop = append(L.lineTop, y)
	L.rowsPre = append(L.rowsPre, rows)
	L.total = y
	return L
}

func z2px(u int64) float64 { return float64(u) / 64 }

func (L *z2layout) at(y float64) Pos {
	if math.IsNaN(y) {
		y = 0
	}
	if L.total == 0 {
		return Pos{Dy: y}
	}
	f := math.Floor(y * 64)
	var target int64
	switch {
	case f >= float64(L.total):
		target = L.total - 1
	case f <= 0:
		target = 0
	default:
		target = int64(f)
	}
	for i := range L.exts {
		e := &L.exts[i]
		if e.h > 0 && target >= e.top && target < e.top+e.h {
			p := Pos{Line: e.line, Row: e.row, Dy: y - z2px(e.top)}
			if e.blk != nil {
				p.Block = e.blk.id
			}
			return p
		}
	}
	panic("z2: no extent")
}

func z2check(tb testing.TB, t Tree, m *z2model, rng *rand.Rand, what string) {
	tb.Helper()
	L := m.layout()
	n := len(m.ls)
	fail := func(format string, a ...any) {
		tb.Helper()
		tb.Fatalf("%s\n%s", what, fmt.Sprintf(format, a...))
	}
	// review 3: Err is set exactly when the test went on with a refused
	// tree, and it "stays on every tree made from that one".
	if (t.Err() != nil) != m.sticky {
		fail("Err = %v, refused tree in use: %v", t.Err(), m.sticky)
	}
	if m.sticky && !errors.Is(t.Err(), ErrHeaderRows) {
		fail("Err = %v, want the first refusal (ErrHeaderRows) kept", t.Err())
	}
	if z2headless(m.ls) {
		fail("the model has hidden lines under a line without rows: no accepted edit may lead here")
	}
	x := t.Exact()
	if x.Count() != n || int64(x.Total()) != L.total {
		fail("Exact: Count %d Total %d want %d, %d", x.Count(), x.Total(), n, L.total)
	}
	for i := 0; i < n; i++ {
		l := &m.ls[i]
		wh := m.rowH(i) * int64(l.rows)
		if l.depth > 0 {
			wh = 0
		}
		if int64(x.Top(i)) != L.lineTop[i] || int64(x.Height(i)) != wh || x.Rows(i) != l.rows || int64(x.RowHeight(i)) != m.rowH(i) {
			fail("Exact line %d: Top %d Height %d Rows %d RowHeight %d, want %d %d %d %d", i, x.Top(i), x.Height(i), x.Rows(i), x.RowHeight(i), L.lineTop[i], wh, l.rows, m.rowH(i))
		}
		if t.HasRow(i, 0) != (l.depth == 0 && l.rows > 0) || t.HasRow(i, l.rows) {
			fail("HasRow(%d, ..)", i)
		}
	}
	for _, e := range L.exts {
		if e.h == 0 {
			continue
		}
		for _, y := range []int64{e.top, e.top + e.h - 1} {
			p, top, ok := x.At(Units(y))
			wantBlk := BlockID(0)
			if e.blk != nil {
				wantBlk = e.blk.id
			}
			if !ok || int64(top) != e.top || p.Line != e.line || p.Row != e.row || p.Block != wantBlk {
				fail("Exact.At(%d) = %+v top %d ok %v, want line %d row %d block %d top %d", y, p, top, ok, e.line, e.row, wantBlk, e.top)
			}
			// R21 (notes/RULINGS.md; rowtree DECISIONS 27): RowAt names only
			// rows that exist. Inside a block whose line has no row it names
			// that line's row 0 if it exists, else the last row above, else
			// the first row below. Everywhere else it equals At's (line, row).
			wl, wr := e.line, e.row
			z2has := func(i int) bool { return i >= 0 && i < n && m.ls[i].depth == 0 && m.ls[i].rows > 0 }
			if e.blk != nil && !z2has(e.line) {
				wl, wr = 0, 0
				found := false
				for i := e.line - 1; i >= 0 && !found; i-- {
					if z2has(i) {
						wl, wr, found = i, m.ls[i].rows-1, true
					}
				}
				for i := e.line; i < n && !found; i++ {
					if z2has(i) {
						wl, wr, found = i, 0, true
					}
				}
			}
			if l, r := x.RowAt(Units(y)); l != wl || r != wr || x.LineAt(Units(y)) != wl {
				fail("Exact.RowAt(%d) = %d,%d want %d,%d", y, l, r, wl, wr)
			}
		}
		if e.blk == nil && int64(x.RowTop(e.line, e.row)) != e.top {
			fail("Exact.RowTop(%d,%d) = %d want %d", e.line, e.row, x.RowTop(e.line, e.row), e.top)
		}
	}
	if t.Count() != n {
		fail("Count %d want %d", t.Count(), n)
	}
	if t.Rows() != L.rowsPre[n] {
		fail("Rows %d want %d", t.Rows(), L.rowsPre[n])
	}
	if t.NumBlocks() != len(L.blockTop) {
		fail("NumBlocks %d want %d", t.NumBlocks(), len(L.blockTop))
	}
	if t.TotalHeight() != z2px(L.total) {
		fail("TotalHeight %v want %v", t.TotalHeight(), z2px(L.total))
	}
	if t.DefaultRowHeight() != z2px(m.def) {
		fail("DefaultRowHeight %v want %v", t.DefaultRowHeight(), z2px(m.def))
	}
	if t.Total() != float32(z2px(L.total)) {
		fail("Total")
	}
	for i := -1; i <= n+1; i++ {
		wantTop := z2px(L.total)
		var wantH float64
		if i >= 0 && i < n {
			wantTop = z2px(L.lineTop[i])
			if m.ls[i].depth == 0 {
				wantH = z2px(m.rowH(i) * int64(m.ls[i].rows))
			}
		} else if i < 0 {
			wantTop = z2px(L.lineTop[0])
		}
		if got := t.LineTop(i); got != wantTop {
			fail("LineTop(%d) = %v want %v", i, got, wantTop)
		}
		if got := t.LineHeight(i); got != wantH {
			fail("LineHeight(%d) = %v want %v", i, got, wantH)
		}
		if t.Top(i) != float32(wantTop) || t.Height(i) != float32(wantH) {
			fail("Top/Height(%d)", i)
		}
		// rows
		ci := min(max(i, 0), n)
		wantRow := L.rowsPre[ci]
		for _, r := range []int{-1, 0, 1, 2, 99} {
			wr := wantRow
			wy := wantTop
			if ci < n && m.ls[ci].depth == 0 && m.ls[ci].rows > 0 {
				c := min(max(r, 0), m.ls[ci].rows-1)
				wr += c
				wy = z2px(L.lineTop[ci] + int64(c)*m.rowH(ci))
			}
			if got := t.RowOf(i, r); got != wr {
				fail("RowOf(%d,%d) = %d want %d", i, r, got, wr)
			}
			if got := t.RowTop(i, r); got != wy {
				fail("RowTop(%d,%d) = %v want %v", i, r, got, wy)
			}
		}
		if i >= 0 && i < n {
			li := t.Line(i)
			if li.Rows != m.ls[i].rows || li.RowHeight != z2px(m.rowH(i)) || li.Hidden != (m.ls[i].depth > 0) {
				fail("Line(%d) = %+v want rows %d h %v depth %d", i, li, m.ls[i].rows, z2px(m.rowH(i)), m.ls[i].depth)
			}
		}
		a, b, ok := t.HiddenRange(i)
		wa, wb, wok := m.hiddenRange(i)
		if a != wa || b != wb || ok != wok {
			fail("HiddenRange(%d) = %d,%d,%v want %d,%d,%v", i, a, b, ok, wa, wb, wok)
		}
	}
	// RowAt for every row and both clamps.
	{
		row := 0
		for i := range m.ls {
			if m.ls[i].depth > 0 {
				continue
			}
			for r := 0; r < m.ls[i].rows; r++ {
				if l, w := t.RowAt(row); l != i || w != r {
					fail("RowAt(%d) = %d,%d want %d,%d", row, l, w, i, r)
				}
				row++
			}
		}
		if row > 0 {
			l0, w0 := t.RowAt(0)
			if l, w := t.RowAt(-5); l != l0 || w != w0 {
				fail("RowAt(-5)")
			}
			l1, w1 := t.RowAt(row - 1)
			if l, w := t.RowAt(row + 5); l != l1 || w != w1 {
				fail("RowAt(past end)")
			}
		} else if l, w := t.RowAt(3); l != 0 || w != 0 {
			fail("RowAt with no rows = %d,%d", l, w)
		}
	}
	// Blocks.
	for id := BlockID(1); id <= m.nextID+2; id++ {
		b, ok := t.Block(id)
		e, wok := L.blockTop[id]
		if ok != wok {
			fail("Block(%d) ok %v want %v", id, ok, wok)
		}
		if !ok {
			continue
		}
		want := Block{ID: id, Line: e.line, Side: e.blk.side, Order: e.blk.order, Height: z2px(e.blk.h), Top: z2px(e.top), Hidden: e.hidden}
		if b != want {
			fail("Block(%d) = %+v want %+v", id, b, want)
		}
	}
	blocksOn := func(first, last int) {
		var want []BlockID
		for _, e := range L.exts {
			if e.blk == nil {
				continue
			}
			if n == 0 || (e.line >= first && e.line <= last) {
				want = append(want, e.blk.id)
			}
		}
		var got []BlockID
		for b := range t.BlocksOn(first, last) {
			got = append(got, b.ID)
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			fail("BlocksOn(%d,%d) = %v want %v", first, last, got, want)
		}
	}
	blocksOn(0, n-1)
	blocksOn(-3, n+3)
	if n > 0 {
		a := rng.IntN(n)
		blocksOn(a, a)
		blocksOn(a, a+rng.IntN(n-a))
	}
	// At, Y, anchors.
	ys := []float64{-1e9, -0.5, 0, z2px(L.total), z2px(L.total) + 3, 1e12, math.NaN(), math.Inf(1), math.Inf(-1)}
	for _, e := range L.exts {
		ys = append(ys, z2px(e.top), z2px(e.top)-1.0/64, z2px(e.top)+1.0/128, z2px(e.top+e.h)-1.0/64)
	}
	for i := 0; i < 6; i++ {
		ys = append(ys, rng.Float64()*z2px(L.total+64)-0.5)
	}
	for _, y := range ys {
		got, want := t.At(y), L.at(y)
		if got != want && !(math.IsNaN(got.Dy) && math.IsNaN(want.Dy) && got.Line == want.Line) {
			fail("At(%v) = %+v want %+v", y, got, want)
		}
		if math.IsNaN(y) || math.IsInf(y, 0) {
			continue
		}
		if L.total > 0 {
			if back := t.Y(got); math.Abs(back-y) > 1e-6*math.Max(1, math.Abs(y)) {
				fail("Y(At(%v)) = %v (pos %+v)", y, back, got)
			}
			if t.LineAt(float32(y)) != L.at(float64(float32(y))).Line {
				fail("LineAt(%v)", y)
			}
		}
		// The anchor callback must only ever be asked about a row that
		// exists (review 3: always, and it must be asked about every text
		// row that does exist: "rowStart is only ever asked about a row
		// that exists (HasRow)", AnchorAt).
		asked := false
		a := t.AnchorAt(y, func(line, row int) (int, bool) {
			asked = true
			if line < 0 || line >= n || m.ls[line].depth > 0 || row < 0 || row >= m.ls[line].rows {
				fail("AnchorAt(%v) asked rowStart(%d,%d): no such row (n=%d)", y, line, row, n)
			}
			if line != got.Line || row != got.Row {
				fail("AnchorAt(%v) asked rowStart(%d,%d) but At is %+v", y, line, row, got)
			}
			return line*1000 + row, true
		})
		if a.Pos != got {
			fail("AnchorAt pos")
		}
		exists := got.Block == 0 && got.Line < n && m.ls[got.Line].depth == 0 && got.Row < m.ls[got.Line].rows
		if asked != exists || a.HasRowStart != exists {
			fail("AnchorAt(%v): asked %v, HasRowStart %v for %+v; that row exists: %v", y, asked, a.HasRowStart, got, exists)
		}
		if ay := t.AnchorY(a, func(off int) (int, int, bool) { return off / 1000, off % 1000, true }); ay != t.Y(got) {
			fail("AnchorY(%+v) = %v want %v", a, ay, t.Y(got))
		}
		if ay := t.AnchorY(a, nil); ay != t.Y(got) {
			fail("AnchorY nil")
		}
	}
	consistent(tb, t)
}

var (
	z2rowH = []float64{0, 0, 0, 13.5, 21.25, 8, 17.1, 1.0 / 64, 0.001, 33.33}
	z2blkH = []float64{0, 7.5, 12, 40.125, 0.004, 17.1}
)

func z2step(rng *rand.Rand, t *Tree, m *z2model, capLines int) string {
	n := len(m.ls)
	anyID := func() BlockID {
		if m.nextID == 0 || rng.IntN(8) == 0 {
			return m.nextID + BlockID(rng.IntN(3)) + 1
		}
		return BlockID(rng.IntN(int(m.nextID))) + 1
	}
	for {
		switch k := rng.IntN(100); {
		case k < 24:
			at := rng.IntN(n + 1)
			switch rng.IntN(6) {
			case 0:
				at = 0
			case 1:
				at = n
			}
			del := 0
			if n-at > 0 {
				del = rng.IntN(min(n-at, 5) + 1)
			}
			switch rng.IntN(14) {
			case 0:
				del = n - at
			case 1:
				at, del = 0, n
			}
			ins := rng.IntN(4)
			if rng.IntN(3) == 0 || n > capLines {
				ins = 0
			}
			*t = t.Splice(at, del, ins)
			m.splice(at, del, ins)
			return fmt.Sprintf("Splice(%d,%d,%d)", at, del, ins)
		case k < 32:
			if n == 0 {
				continue
			}
			line, rows := rng.IntN(n), rng.IntN(4)
			cand := slices.Clone(m.ls)
			cand[line].rows = rows
			z2try(rng, t, m, t.SetWrap(line, rows), cand, "SetWraps") // SetWrap reports as SetWraps
			return fmt.Sprintf("SetWrap(%d,%d)", line, rows)
		case k < 42:
			if n == 0 {
				continue
			}
			a := rng.IntN(n)
			b := a + rng.IntN(min(n-a, 8))
			switch rng.IntN(10) {
			case 0:
				a, b = 0, n-1
			case 1:
				b = n - 1
			case 2:
				a = 0
			}
			rows := rng.IntN(3)
			if rng.IntN(2) == 0 {
				rows = 0
			}
			cand := slices.Clone(m.ls)
			for i := a; i <= b; i++ {
				cand[i].rows = rows
			}
			z2try(rng, t, m, t.SetWraps(a, b, rows), cand, "SetWraps")
			return fmt.Sprintf("SetWraps(%d,%d,%d)", a, b, rows)
		case k < 48:
			if n == 0 {
				continue
			}
			line, h := rng.IntN(n), z2rowH[rng.IntN(len(z2rowH))]
			*t = t.SetRowHeight(line, h)
			m.ls[line].h = z2units(h)
			return fmt.Sprintf("SetRowHeight(%d,%v)", line, h)
		case k < 60:
			if n == 0 {
				continue
			}
			a := rng.IntN(n)
			b := a + rng.IntN(min(n-a, 6))
			switch rng.IntN(10) {
			case 0:
				b = n - 1
			case 1:
				a = 0
			}
			by := 1
			var next Tree
			op := "Fold"
			if rng.IntN(2) == 0 {
				by = -1
				next, op = t.Unfold(a, b), "Unfold"
			} else {
				next = t.Fold(a, b)
			}
			cand := slices.Clone(m.ls)
			for i := a + 1; i <= b; i++ {
				// 65535 folds over one line cannot be reached in these runs,
				// so ErrFoldDepth is not modelled here (see zz_review3).
				cand[i].depth = max(cand[i].depth+by, 0)
			}
			z2try(rng, t, m, next, cand, op)
			return fmt.Sprintf("Fold%+d(%d,%d)", by, a, b)
		case k < 63:
			if n == 0 {
				continue
			}
			line := rng.IntN(n)
			*t = t.Unhide(line)
			if a, b, ok := m.hiddenRange(line); ok {
				for i := a; i <= b; i++ {
					m.ls[i].depth = 0
				}
			}
			return fmt.Sprintf("Unhide(%d)", line)
		case k < 77:
			if n == 0 {
				continue
			}
			line, side, order, h := rng.IntN(n), Side(rng.IntN(2)), rng.IntN(5)-2, z2blkH[rng.IntN(len(z2blkH))]
			if rng.IntN(3) == 0 {
				order = -int(m.nextID)
			}
			var id BlockID
			*t, id = t.AddBlock(line, side, order, h)
			m.nextID++
			if id != m.nextID {
				panic(fmt.Sprintf("AddBlock id %d, model %d", id, m.nextID))
			}
			m.put(z2blk{id: id, order: order, h: z2units(h)}, line, side)
			return fmt.Sprintf("AddBlock(%d,%v,%d,%v)=%d", line, side, order, h, id)
		case k < 83:
			id := anyID()
			var ok bool
			*t, ok = t.RemoveBlock(id)
			if _, mok := m.takeBlk(id); ok != mok {
				panic(fmt.Sprintf("RemoveBlock(%d) = %v, model %v", id, ok, mok))
			}
			return fmt.Sprintf("RemoveBlock(%d)", id)
		case k < 90:
			if n == 0 {
				continue
			}
			id, line, side := anyID(), rng.IntN(n), Side(rng.IntN(2))
			var ok bool
			*t, ok = t.MoveBlock(id, line, side)
			b, mok := m.takeBlk(id)
			if mok {
				m.put(b, line, side)
			}
			if ok != mok {
				panic(fmt.Sprintf("MoveBlock(%d) = %v, model %v", id, ok, mok))
			}
			return fmt.Sprintf("MoveBlock(%d,%d,%v)", id, line, side)
		case k < 95:
			id, h := anyID(), z2blkH[rng.IntN(len(z2blkH))]
			var ok bool
			*t, ok = t.ResizeBlock(id, h)
			l, i := m.find(id)
			if l != nil {
				nl := append([]z2blk(nil), *l...)
				nl[i].h = z2units(h)
				*l = nl
			}
			if ok != (l != nil) {
				panic(fmt.Sprintf("ResizeBlock(%d) = %v", id, ok))
			}
			return fmt.Sprintf("ResizeBlock(%d,%v)", id, h)
		case k < 98:
			h := []float64{16, 0, 18.5, 1.0 / 64, 17.1, 0.003}[rng.IntN(6)]
			*t = t.SetDefaultRowHeight(h)
			m.def = z2units(h)
			return fmt.Sprintf("SetDefaultRowHeight(%v)", h)
		default:
			*t = t.ResetWraps()
			for i := range m.ls {
				m.ls[i].rows = 1
			}
			return "ResetWraps"
		}
	}
}

func z2run(tb testing.TB, seed uint64, steps, start, capLines int) (refusals int) {
	rng := rand.New(rand.NewPCG(seed, 0x5eed2))
	tree := New(start, 16)
	m := &z2model{def: 16 * 64}
	for i := 0; i < start; i++ {
		m.ls = append(m.ls, m.fresh())
	}
	var hist []string
	for i := 0; i < steps; i++ {
		// A scroll position on a text row, to carry through a splice.
		L := m.layout()
		var pos Pos
		posUID := -1
		if L.total > 0 {
			pos = tree.At(rng.Float64() * z2px(L.total))
			if pos.Block == 0 {
				posUID = m.ls[pos.Line].uid
			}
		}
		var desc string
		var sAt, sDel, sIns int
		func() {
			defer func() {
				if r := recover(); r != nil {
					tb.Fatalf("seed %d step %d: panic %v\nhistory tail: %v", seed, i, r, hist[max(0, len(hist)-15):])
				}
			}()
			desc = z2step(rng, &tree, m, capLines)
		}()
		hist = append(hist, desc)
		what := fmt.Sprintf("seed %d step %d after %v", seed, i, hist[max(0, len(hist)-15):])
		z2check(tb, tree, m, rng, what)
		if posUID >= 0 {
			if k, _ := fmt.Sscanf(desc, "Splice(%d,%d,%d)", &sAt, &sDel, &sIns); k == 3 {
				p2 := pos.Splice(sAt, sDel, sIns)
				removed := pos.Line >= sAt && pos.Line < sAt+sDel
				if !removed {
					if p2.Line >= len(m.ls) || m.ls[p2.Line].uid != posUID || p2.Row != pos.Row || p2.Dy != pos.Dy {
						tb.Fatalf("%s\nPos %+v -> %+v does not name the same line", what, pos, p2)
					}
				} else if p2.Line != sAt || p2.Row != 0 || p2.Dy != 0 {
					tb.Fatalf("%s\nPos on removed line %+v -> %+v", what, pos, p2)
				}
			}
		}
	}
	return m.refusals
}

func TestZZReview2Model(t *testing.T) {
	seeds := 100
	if testing.Short() {
		seeds = 8
	}
	if s := os.Getenv("Z2_SEEDS"); s != "" {
		seeds, _ = strconv.Atoi(s)
	}
	base := uint64(1)
	if s := os.Getenv("Z2_BASE"); s != "" {
		base, _ = strconv.ParseUint(s, 10, 64)
	}
	t.Logf("seeds %d..%d", base, base+uint64(seeds)-1)
	refusals := 0
	for s := base; s < base+uint64(seeds); s++ {
		refusals += z2run(t, s, 300, int(s%9)*3, 40)
	}
	if refusals == 0 {
		t.Fatal("review 3: no edit was refused in any run, so the refusal contract was not tested")
	}
	t.Logf("%d refused edits", refusals)
}

func TestZZReview2ModelDeep(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	for s := uint64(9000); s < 9012; s++ {
		if z2run(t, s, 2500, 200, 400) == 0 {
			t.Fatalf("review 3: seed %d: no edit was refused, so the refusal contract was not tested", s)
		}
	}
}
