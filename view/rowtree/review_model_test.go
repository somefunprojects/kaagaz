package rowtree

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// An independent model written from doc.go: a slice of lines, each owning
// its blocks. Nothing here is shared with model_test.go.

type r1blk struct {
	id    BlockID
	order int
	h     float64
}

type r1line struct {
	rows  int
	h     float64 // 0: default
	depth int
	ab    []r1blk // above, sorted (order, id)
	be    []r1blk // below, sorted (order, id)
}

type r1model struct {
	def   float64
	ls    []r1line
	orphA []r1blk // blocks while there are no lines
	orphB []r1blk
	next  BlockID
	dead  []BlockID
}

func r1sort(b []r1blk) []r1blk {
	sort.SliceStable(b, func(i, j int) bool {
		if b[i].order != b[j].order {
			return b[i].order < b[j].order
		}
		return b[i].id < b[j].id
	})
	return b
}

func (m *r1model) copy() *r1model {
	c := &r1model{def: m.def, next: m.next}
	c.dead = append([]BlockID(nil), m.dead...)
	c.orphA = append([]r1blk(nil), m.orphA...)
	c.orphB = append([]r1blk(nil), m.orphB...)
	c.ls = make([]r1line, len(m.ls))
	for i, l := range m.ls {
		l.ab = append([]r1blk(nil), l.ab...)
		l.be = append([]r1blk(nil), l.be...)
		c.ls[i] = l
	}
	return c
}

func (m *r1model) splice(at, del, ins int) {
	if del == 0 && ins == 0 {
		return
	}
	var A, B []r1blk
	visGone := false
	for _, l := range m.ls[at : at+del] {
		A = append(A, l.ab...)
		B = append(B, l.be...)
		if l.depth == 0 {
			visGone = true
		}
	}
	A = append(A, m.orphA...)
	B = append(B, m.orphB...)
	m.orphA, m.orphB = nil, nil
	tail := append([]r1line(nil), m.ls[at+del:]...)
	head := m.ls[:at:at]
	// A fold that lost its header opens, up to the next visible line.
	if visGone && len(tail) > 0 && tail[0].depth > 0 {
		for i := 0; i < len(tail) && tail[i].depth > 0; i++ {
			tail[i].depth = 0
		}
	}
	d := 0
	if len(head) > 0 && len(tail) > 0 {
		d = min(head[len(head)-1].depth, tail[0].depth)
	}
	ls := append([]r1line(nil), head...)
	for i := 0; i < ins; i++ {
		ls = append(ls, r1line{rows: 1, depth: d})
	}
	ls = append(ls, tail...)
	m.ls = ls
	if len(ls) == 0 {
		m.orphA, m.orphB = r1sort(A), r1sort(B)
		return
	}
	// Above blocks: onto line at, if there is one. Below: onto line
	// at+ins-1, if there is one. Otherwise the one neighbour takes all.
	if at >= len(ls) {
		B = append(B, A...)
		A = nil
	}
	if at+ins-1 < 0 {
		A = append(A, B...)
		B = nil
	}
	if len(A) > 0 {
		ls[at].ab = r1sort(append(ls[at].ab, A...))
	}
	if len(B) > 0 {
		ls[at+ins-1].be = r1sort(append(ls[at+ins-1].be, B...))
	}
}

func (m *r1model) hiddenRange(line int) (int, int, bool) {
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

func (m *r1model) add(line int, side Side, order int, h float64) BlockID {
	m.next++
	b := r1blk{m.next, order, h}
	m.put(b, line, side)
	return b.id
}

func (m *r1model) put(b r1blk, line int, side Side) {
	if side == Above {
		m.ls[line].ab = r1sort(append(m.ls[line].ab, b))
	} else {
		m.ls[line].be = r1sort(append(m.ls[line].be, b))
	}
}

// lists returns every block list.
func (m *r1model) lists() []*[]r1blk {
	out := []*[]r1blk{&m.orphA, &m.orphB}
	for i := range m.ls {
		out = append(out, &m.ls[i].ab, &m.ls[i].be)
	}
	return out
}

func (m *r1model) takeBlk(id BlockID) (r1blk, bool) {
	for _, l := range m.lists() {
		for i, b := range *l {
			if b.id == id {
				*l = append((*l)[:i:i], (*l)[i+1:]...)
				return b, true
			}
		}
	}
	return r1blk{}, false
}

func (m *r1model) resize(id BlockID, h float64) bool {
	for _, l := range m.lists() {
		for i := range *l {
			if (*l)[i].id == id {
				(*l)[i].h = h
				return true
			}
		}
	}
	return false
}

// r1ext is one thing with a vertical extent, in top-to-bottom order.
type r1ext struct {
	top, h float64
	pos    Pos // with Dy 0
}

type r1layout struct {
	lineTop []float64
	lineH   []float64
	rowOf   []int // row number of each line's first row
	rows    int
	total   float64
	blocks  []Block
	ext     []r1ext
}

func (m *r1model) layout() r1layout {
	var l r1layout
	y := 0.0
	blk := func(b r1blk, line int, side Side, hidden bool) {
		l.blocks = append(l.blocks, Block{ID: b.id, Line: line, Side: side, Order: b.order, Height: b.h, Top: y, Hidden: hidden})
		if !hidden {
			l.ext = append(l.ext, r1ext{y, b.h, Pos{Line: line, Block: b.id}})
			y += b.h
		}
	}
	for _, b := range m.orphA {
		blk(b, 0, Above, false)
	}
	for _, b := range m.orphB {
		blk(b, 0, Below, false)
	}
	for i, ln := range m.ls {
		hid := ln.depth > 0
		for _, b := range ln.ab {
			blk(b, i, Above, hid)
		}
		l.lineTop = append(l.lineTop, y)
		l.rowOf = append(l.rowOf, l.rows)
		rh := ln.h
		if rh == 0 {
			rh = m.def
		}
		if hid {
			l.lineH = append(l.lineH, 0)
		} else {
			l.lineH = append(l.lineH, float64(ln.rows)*rh)
			for r := 0; r < ln.rows; r++ {
				l.ext = append(l.ext, r1ext{y, rh, Pos{Line: i, Row: r}})
				y += rh
			}
			l.rows += ln.rows
		}
		for _, b := range ln.be {
			blk(b, i, Below, hid)
		}
	}
	l.total = y
	return l
}

// at is the documented At: the place whose extent contains y.
func (l *r1layout) at(y float64) Pos {
	var live []r1ext
	for _, e := range l.ext {
		if e.h > 0 {
			live = append(live, e)
		}
	}
	if len(live) == 0 {
		return Pos{Dy: y}
	}
	pick := live[len(live)-1]
	for _, e := range live {
		if y < e.top+e.h {
			pick = e
			break
		}
	}
	p := pick.pos
	p.Dy = y - pick.top
	return p
}

// items is the canonical item sequence the docs describe, without labels.
func (m *r1model) items() []item {
	var out []item
	blk := func(b r1blk, side Side, hidden bool) {
		out = append(out, item{id: b.id, side: side, order: b.order, h: toUnits(b.h), hidden: hidden})
	}
	for _, b := range m.orphA {
		blk(b, Above, false)
	}
	for _, b := range m.orphB {
		blk(b, Below, false)
	}
	for i, ln := range m.ls {
		for _, b := range ln.ab {
			blk(b, Above, ln.depth > 0)
		}
		run := item{lines: 1, rows: int32(ln.rows), depth: uint16(ln.depth), h: toUnits(ln.h)}
		if k := len(out) - 1; i > 0 && len(ln.ab) == 0 && k >= 0 && out[k].sameRun(&run) {
			out[k].lines++
		} else {
			out = append(out, run)
		}
		for _, b := range ln.be {
			blk(b, Below, ln.depth > 0)
		}
	}
	return out
}

// r1dump is everything observable about a tree through the public API,
// for snapshot (persistence) comparison.
func r1dump(t Tree) string {
	var sb strings.Builder
	defer func() { _ = sb }()
	s := fmt.Sprintf("n=%d rows=%d nb=%d tot=%v def=%v\n", t.Count(), t.Rows(), t.NumBlocks(), t.TotalHeight(), t.DefaultRowHeight())
	for i := 0; i < t.Count(); i++ {
		a, b, ok := t.HiddenRange(i)
		fmt.Fprintf(&sb, "%d %+v top=%v h=%v ro=%d hr=%d,%d,%v\n", i, t.Line(i), t.LineTop(i), t.LineHeight(i), t.RowOf(i, 0), a, b, ok)
	}
	for b := range t.BlocksOn(0, t.Count()-1) {
		bb, ok := t.Block(b.ID)
		fmt.Fprintf(&sb, "%+v %+v %v\n", b, bb, ok)
	}
	fmt.Fprintf(&sb, "%+v", t.all())
	return s + sb.String()
}

func r1check(tb testing.TB, t Tree, m *r1model, what string) {
	tb.Helper()
	fail := func(f string, a ...any) {
		tb.Helper()
		tb.Fatalf("%s: %s\nitems: %+v", what, fmt.Sprintf(f, a...), t.all())
	}
	l := m.layout()
	n := len(m.ls)
	if t.Count() != n || t.Rows() != l.rows || t.NumBlocks() != len(l.blocks) || t.TotalHeight() != l.total {
		fail("Count/Rows/NumBlocks/Total = %d/%d/%d/%v, model %d/%d/%d/%v", t.Count(), t.Rows(), t.NumBlocks(), t.TotalHeight(), n, l.rows, len(l.blocks), l.total)
	}
	// Canonical form: the items are a function of the content.
	got := t.all()
	var last uint64
	for i := range got {
		if got[i].isBlock() {
			if got[i].label <= last {
				fail("labels not increasing at item %d", i)
			}
			last = got[i].label
			got[i].label = 0
		}
	}
	want := m.items()
	if len(got) != len(want) {
		fail("items differ from canonical rebuild:\n got %+v\nwant %+v", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			fail("item %d differs from canonical rebuild:\n got %+v\nwant %+v", i, got[i], want[i])
		}
	}
	for i, ln := range m.ls {
		rh := ln.h
		if rh == 0 {
			rh = m.def
		}
		if g, w := t.Line(i), (LineInfo{ln.rows, rh, ln.depth > 0}); g != w {
			fail("Line(%d) = %+v, model %+v", i, g, w)
		}
		if g := t.LineTop(i); g != l.lineTop[i] {
			fail("LineTop(%d) = %v, model %v", i, g, l.lineTop[i])
		}
		if g := t.LineHeight(i); g != l.lineH[i] {
			fail("LineHeight(%d) = %v, model %v", i, g, l.lineH[i])
		}
		if float64(t.Top(i)) != float64(float32(l.lineTop[i])) || float64(t.Height(i)) != float64(float32(l.lineH[i])) {
			fail("Top/Height(%d)", i)
		}
		a, b, ok := t.HiddenRange(i)
		ma, mb, mok := m.hiddenRange(i)
		if a != ma || b != mb || ok != mok {
			fail("HiddenRange(%d) = %d,%d,%v model %d,%d,%v", i, a, b, ok, ma, mb, mok)
		}
		if ln.depth > 0 {
			if g := t.RowOf(i, 0); g != l.rowOf[i] {
				fail("RowOf(hidden %d) = %d, model %d", i, g, l.rowOf[i])
			}
			continue
		}
		for r := -1; r <= ln.rows; r++ {
			rc := clamp(r, 0, ln.rows-1)
			if g := t.RowOf(i, r); g != l.rowOf[i]+rc {
				fail("RowOf(%d,%d) = %d, model %d", i, r, g, l.rowOf[i]+rc)
			}
			if g := t.RowTop(i, r); g != l.lineTop[i]+float64(rc)*rh {
				fail("RowTop(%d,%d) = %v", i, r, g)
			}
			if gl, gr := t.RowAt(l.rowOf[i] + rc); gl != i || gr != rc {
				fail("RowAt(%d) = %d,%d, model %d,%d", l.rowOf[i]+rc, gl, gr, i, rc)
			}
		}
	}
	if t.LineTop(n) != l.total || t.LineTop(n+7) != l.total || t.LineHeight(n) != 0 || t.RowOf(n, 0) != l.rows {
		fail("past-the-end queries")
	}
	// Blocks.
	var seq []Block
	for b := range t.BlocksOn(0, n-1) {
		seq = append(seq, b)
	}
	if !reflect.DeepEqual(seq, l.blocks) && !(len(seq) == 0 && len(l.blocks) == 0) {
		fail("BlocksOn(all):\n got %+v\nwant %+v", seq, l.blocks)
	}
	for _, b := range l.blocks {
		if g, ok := t.Block(b.ID); !ok || g != b {
			fail("Block(%d) = %+v,%v model %+v", b.ID, g, ok, b)
		}
	}
	for _, id := range m.dead {
		if _, ok := t.Block(id); ok {
			fail("Block(%d) exists after removal", id)
		}
	}
	if _, ok := t.Block(m.next + 1); ok {
		fail("Block(unallocated) exists")
	}
	if n > 0 {
		a, b := n/3, 2*n/3
		var w []Block
		for _, x := range l.blocks {
			if x.Line >= a && x.Line <= b {
				w = append(w, x)
			}
		}
		var g []Block
		for x := range t.BlocksOn(a, b) {
			g = append(g, x)
		}
		if !reflect.DeepEqual(g, w) && !(len(g) == 0 && len(w) == 0) {
			fail("BlocksOn(%d,%d):\n got %+v\nwant %+v", a, b, g, w)
		}
	}
	// At.
	ys := []float64{-3, l.total, l.total + 9}
	for _, e := range l.ext {
		ys = append(ys, e.top, e.top+e.h/2, e.top+e.h-1.0/64)
	}
	for _, y := range ys {
		if g, w := t.At(y), l.at(y); g != w {
			fail("At(%v) = %+v, model %+v (total %v)", y, g, w, l.total)
		}
		if l.total > 0 {
			if g := t.Y(t.At(y)); g != y {
				fail("Y(At(%v)) = %v", y, g)
			}
			if g, w := t.LineAt(float32(y)), l.at(float64(float32(y))).Line; g != w {
				fail("LineAt(%v) = %d, model %d", y, g, w)
			}
		}
	}
}

// r1cap is the line count above which random splices stop inserting.
var r1cap = 60

var (
	r1rowH = []float64{0, 0, 0, 13.5, 21.25, 8}
	r1blkH = []float64{0, 7.5, 12, 40.125}
)

// r1step applies one random operation to tree and model.
func r1step(rng *rand.Rand, t *Tree, m *r1model) string {
	n := len(m.ls)
	anyID := func() BlockID {
		if m.next == 0 || rng.IntN(8) == 0 {
			return m.next + BlockID(rng.IntN(3)) + 1 // never allocated
		}
		return BlockID(rng.IntN(int(m.next))) + 1 // live or dead
	}
	for {
		switch k := rng.IntN(100); {
		case k < 28: // splice, biased to the edges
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
			switch rng.IntN(12) {
			case 0:
				del = n - at
			case 1:
				at, del = 0, n
			}
			ins := rng.IntN(4)
			if rng.IntN(3) == 0 {
				ins = 0
			}
			if n > r1cap {
				ins = 0
			}
			*t = t.Splice(at, del, ins)
			m.splice(at, del, ins)
			return fmt.Sprintf("Splice(%d,%d,%d)", at, del, ins)
		case k < 36:
			if n == 0 {
				continue
			}
			line, rows := rng.IntN(n), 1+rng.IntN(4)
			*t = t.SetWrap(line, rows)
			m.ls[line].rows = rows
			return fmt.Sprintf("SetWrap(%d,%d)", line, rows)
		case k < 42:
			if n == 0 {
				continue
			}
			line, h := rng.IntN(n), r1rowH[rng.IntN(len(r1rowH))]
			*t = t.SetRowHeight(line, h)
			m.ls[line].h = h
			return fmt.Sprintf("SetRowHeight(%d,%v)", line, h)
		case k < 54: // fold / unfold, possibly mismatched
			if n == 0 {
				continue
			}
			a := rng.IntN(n)
			b := a + rng.IntN(min(n-a, 6))
			if rng.IntN(10) == 0 {
				b = n - 1
			}
			by := 1
			if rng.IntN(2) == 0 {
				by = -1
				*t = t.Unfold(a, b)
			} else {
				*t = t.Fold(a, b)
			}
			for i := a + 1; i <= b; i++ {
				m.ls[i].depth = max(m.ls[i].depth+by, 0)
			}
			return fmt.Sprintf("Fold%+d(%d,%d)", by, a, b)
		case k < 58:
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
		case k < 74:
			if n == 0 {
				continue
			}
			line, side, order, h := rng.IntN(n), Side(rng.IntN(2)), rng.IntN(5)-2, r1blkH[rng.IntN(len(r1blkH))]
			if rng.IntN(3) == 0 {
				order = -int(m.next) // each sorts before the previous
			}
			var id BlockID
			*t, id = t.AddBlock(line, side, order, h)
			if w := m.add(line, side, order, h); w != id {
				panic(fmt.Sprintf("AddBlock id %d, model %d", id, w))
			}
			return fmt.Sprintf("AddBlock(%d,%v,%d,%v)=%d", line, side, order, h, id)
		case k < 82:
			id := anyID()
			var ok bool
			*t, ok = t.RemoveBlock(id)
			_, mok := m.takeBlk(id)
			if mok {
				m.dead = append(m.dead, id)
			}
			if ok != mok {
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
			id, h := anyID(), r1blkH[rng.IntN(len(r1blkH))]
			var ok bool
			*t, ok = t.ResizeBlock(id, h)
			if mok := m.resize(id, h); ok != mok {
				panic(fmt.Sprintf("ResizeBlock(%d) = %v, model %v", id, ok, mok))
			}
			return fmt.Sprintf("ResizeBlock(%d,%v)", id, h)
		case k < 97:
			h := []float64{16, 0, 18.5, 1.0 / 64}[rng.IntN(4)]
			*t = t.SetDefaultRowHeight(h)
			m.def = h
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

func r1run(tb testing.TB, seed uint64, steps, start int) {
	rng := rand.New(rand.NewPCG(seed, 99))
	tree := New(start, 16)
	m := &r1model{def: 16, ls: make([]r1line, start)}
	for i := range m.ls {
		m.ls[i].rows = 1
	}
	type snap struct {
		t    Tree
		dump string
		at   int
	}
	var snaps []snap
	var hist []string
	for i := 0; i < steps; i++ {
		if i%17 == 0 {
			snaps = append(snaps, snap{tree, r1dump(tree), i})
			if len(snaps) > 6 {
				snaps = snaps[1:]
			}
		}
		var desc string
		func() {
			defer func() {
				if r := recover(); r != nil {
					tb.Fatalf("seed %d step %d: panic %v\nhistory tail: %v\nitems before: %+v", seed, i, r, hist[max(0, len(hist)-12):], tree.all())
				}
			}()
			desc = r1step(rng, &tree, m)
		}()
		hist = append(hist, desc)
		r1check(tb, tree, m, fmt.Sprintf("seed %d step %d after %v", seed, i, hist[max(0, len(hist)-12):]))
		for _, s := range snaps {
			if d := r1dump(s.t); d != s.dump {
				tb.Fatalf("seed %d step %d (%s): snapshot from step %d changed\nwas %s\nnow %s", seed, i, desc, s.at, s.dump, d)
			}
		}
	}
}

func TestReview1Model(t *testing.T) {
	seeds := 400
	if testing.Short() {
		seeds = 40
	}
	// The same seeds and steps as the reviewer wrote, shared out over
	// parallel subtests so that the race detector run stays short.
	const workers = 8
	for w := 0; w < workers; w++ {
		t.Run(fmt.Sprint("seeds", w, "mod", workers), func(t *testing.T) {
			t.Parallel()
			for seed := w; seed < seeds; seed += workers {
				r1run(t, uint64(seed), 400, []int{0, 1, 2, 5, 30}[seed%5])
			}
		})
	}
}

func FuzzReview1(f *testing.F) {
	f.Add(uint64(1), uint16(100), uint8(3))
	f.Fuzz(func(t *testing.T, seed uint64, steps uint16, start uint8) {
		r1run(t, seed, int(steps%600), int(start%40))
	})
}

// The same on a tree of a few thousand items, so that edits cross leaf and
// branch boundaries of the underlying sum-tree and snapshots share nodes
// several levels deep.
func TestReview1ModelLarge(t *testing.T) {
	defer func(c int) { r1cap = c }(r1cap)
	r1cap = 2500
	seeds, steps := uint64(3), 6000
	if testing.Short() {
		seeds, steps = 1, 600
	}
	for seed := uint64(0); seed < seeds; seed++ {
		rng := rand.New(rand.NewPCG(seed, 1234))
		const start = 2000
		tree := New(start, 16)
		m := &r1model{def: 16, ls: make([]r1line, start)}
		for i := range m.ls {
			m.ls[i].rows = 1
		}
		for i := 0; i < start; i += 2 {
			tree = tree.SetWrap(i, 2+i%3)
			m.ls[i].rows = 2 + i%3
			if i%10 == 0 {
				var id BlockID
				tree, id = tree.AddBlock(i, Side(i/10%2), 0, 12)
				if id != m.add(i, Side(i/10%2), 0, 12) {
					t.Fatal("id")
				}
			}
		}
		r1check(t, tree, m, "setup")
		type snap struct {
			t    Tree
			dump string
			at   int
		}
		var snaps []snap
		var hist []string
		for i := 0; i < steps; i++ {
			if i%1000 == 0 {
				snaps = append(snaps, snap{tree, r1dump(tree), i})
			}
			hist = append(hist, r1step(rng, &tree, m))
			if len(m.ls) < 500 { // a whole-file delete: grow back
				tree = tree.Splice(len(m.ls), 0, 1500)
				m.splice(len(m.ls), 0, 1500)
				for j := 0; j < len(m.ls); j += 3 {
					tree = tree.SetRowHeight(j, 8)
					m.ls[j].h = 8
				}
			}
			if i%150 == 149 {
				r1check(t, tree, m, fmt.Sprintf("seed %d step %d after %v", seed, i, hist[max(0, len(hist)-150):]))
			}
		}
		for _, s := range snaps {
			if d := r1dump(s.t); d != s.dump {
				t.Fatalf("seed %d: snapshot from step %d changed", seed, s.at)
			}
		}
	}
}
