package rowtree

import (
	"errors"
	"math"
	"math/big"
	"math/rand/v2"
	"slices"
	"testing"
)

// ADJUDICATED by review 3: rewritten. This test pinned saturation ("every y
// the tree reports must be min(MaxInt64, exact sum)"), the contract that
// this reviewer's own TestZZReview2SaturatedQueriesDisagree shows to be
// unanswerable and that ruling R11 replaced: "Total height is capped at 2^53
// units and checked on every edit; an edit that would exceed a limit, or put
// hidden lines under a header with no row, returns the tree unchanged with
// Err() set." Same seeds, same operations and same extreme values as
// before; what is asserted now:
//   - an edit is refused exactly when the big-integer total after it is
//     above 2^53 units (ErrTooTall) or it leaves hidden lines under a
//     visible line without rows (ErrHeaderRows); never otherwise;
//   - a refused edit returns, item for item, the tree it was applied to,
//     AddBlock with ID 0;
//   - every y of every accepted tree is the exact sum, in Units and in
//     float64 pixels alike, never capped; At, RowAt and RowTop agree.
func TestZZReview2SaturationExact(t *testing.T) {
	limit := new(big.Int).Lsh(big.NewInt(1), 53)
	rowsSet := []int{0, 1, 2, math.MaxInt32, 1 << 20, 7}
	hSet := []float64{0, MaxHeight, 1e300, math.MaxFloat64, 1 << 29, 1.0 / 64, 17.1}
	type ln struct {
		rows   int
		h      int64
		depth  int
		ab, be []int64
	}
	clone := func(ls []ln) []ln {
		out := make([]ln, len(ls))
		for i, l := range ls {
			l.ab, l.be = append([]int64(nil), l.ab...), append([]int64(nil), l.be...)
			out[i] = l
		}
		return out
	}
	rowH := func(l *ln, def int64) int64 {
		if l.h != 0 {
			return l.h
		}
		return def
	}
	total := func(ls []ln, def int64) *big.Int {
		y := new(big.Int)
		for i := range ls {
			l := &ls[i]
			if l.depth > 0 {
				continue
			}
			for _, b := range append(append([]int64(nil), l.ab...), l.be...) {
				y.Add(y, big.NewInt(b))
			}
			y.Add(y, new(big.Int).Mul(big.NewInt(rowH(l, def)), big.NewInt(int64(l.rows))))
		}
		return y
	}
	headless := func(ls []ln) bool {
		for i := 1; i < len(ls); i++ {
			if ls[i].depth > 0 && ls[i-1].depth == 0 && ls[i-1].rows == 0 {
				return true
			}
		}
		return false
	}
	tall, headers, accepted := 0, 0, 0
	for seed := uint64(1); seed <= 300; seed++ {
		rng := rand.New(rand.NewPCG(seed, 7))
		n := 1 + rng.IntN(40)
		def := hSet[rng.IntN(len(hSet))]
		tree := New(n, def)
		if tree.Err() != nil {
			t.Fatalf("seed %d: New(%d, %v): %v", seed, n, def, tree.Err())
		}
		ls := make([]ln, n)
		for i := range ls {
			ls[i].rows = 1
		}
		for k := 0; k < 30; k++ {
			a := rng.IntN(n)
			b := a + rng.IntN(n-a)
			cand, candDef := clone(ls), def
			var next Tree
			var id BlockID
			var op string
			switch rng.IntN(5) {
			case 0:
				r := rowsSet[rng.IntN(len(rowsSet))]
				next, op = tree.SetWraps(a, b, r), "SetWraps"
				for i := a; i <= b; i++ {
					cand[i].rows = r
				}
			case 1:
				h := hSet[rng.IntN(len(hSet))]
				next, op = tree.SetRowHeight(a, h), "SetRowHeight"
				cand[a].h = z2units(h)
			case 2:
				h := hSet[rng.IntN(len(hSet))]
				side := Side(rng.IntN(2))
				next, id = tree.AddBlock(a, side, k, h) // order k: stacking order is insertion order
				op = "AddBlock"
				if side == Above {
					cand[a].ab = append(cand[a].ab, z2units(h))
				} else {
					cand[a].be = append(cand[a].be, z2units(h))
				}
			case 3:
				next, op = tree.Fold(a, b), "Fold"
				for i := a + 1; i <= b; i++ {
					cand[i].depth++
				}
			case 4:
				candDef = hSet[rng.IntN(len(hSet))]
				next, op = tree.SetDefaultRowHeight(candDef), "SetDefaultRowHeight"
			}
			tooTall := total(cand, z2units(candDef)).Cmp(limit) > 0
			noHeader := headless(cand)
			if !tooTall && !noHeader {
				if next.Err() != nil {
					t.Fatalf("seed %d step %d: %s refused (%v), but the result has a header for every fold and is %v units tall", seed, k, op, next.Err(), total(cand, z2units(candDef)))
				}
				if op == "AddBlock" && id == 0 {
					t.Fatalf("seed %d step %d: AddBlock accepted with ID 0", seed, k)
				}
				tree, ls, def = next, cand, candDef
				accepted++
				continue
			}
			// Refused: Err says why, and nothing changed.
			var ee *EditError
			err := next.Err()
			if !errors.As(err, &ee) || ee.OutOfStep || ee.Op != op {
				t.Fatalf("seed %d step %d: %s must be refused (too tall: %v, no header row: %v, %v units); Err = %v", seed, k, op, tooTall, noHeader, total(cand, z2units(candDef)), err)
			}
			if !(tooTall && errors.Is(err, ErrTooTall)) && !(noHeader && errors.Is(err, ErrHeaderRows)) {
				t.Fatalf("seed %d step %d: %s refused with %v; too tall: %v, no header row: %v", seed, k, op, err, tooTall, noHeader)
			}
			if op == "AddBlock" && id != 0 {
				t.Fatalf("seed %d step %d: refused AddBlock returned ID %d", seed, k, id)
			}
			if !slices.Equal(tree.all(), next.all()) || tree.rowH != next.rowH || tree.lastID != next.lastID || tree.NumBlocks() != next.NumBlocks() {
				t.Fatalf("seed %d step %d: refused %s changed the tree:\n old %+v\n new %+v", seed, k, op, tree.all(), next.all())
			}
			if tooTall {
				tall++
			}
			if noHeader {
				headers++
			}
			// "the tree from before an edit is the way back from it": go on
			// with tree, which has no error.
		}
		if tree.Err() != nil {
			t.Fatalf("seed %d: Err %v on a tree no edit of which was refused", seed, tree.Err())
		}
		x := tree.Exact()
		defU := z2units(def)
		y := new(big.Int)
		exact := func(what string, got Units, gotPx float64, want *big.Int) {
			t.Helper()
			if !want.IsInt64() || int64(got) != want.Int64() || gotPx != float64(want.Int64())/64 {
				t.Fatalf("seed %d: %s = %d units, %v px; want exactly %v units", seed, what, got, gotPx, want)
			}
		}
		prev := Units(-1)
		for i := range ls {
			l := &ls[i]
			if l.depth == 0 {
				for _, b := range l.ab {
					y.Add(y, big.NewInt(b))
				}
			}
			exact("Top", x.Top(i), tree.LineTop(i), y)
			if x.Top(i) < prev {
				t.Fatalf("seed %d: Top(%d) = %d after %d", seed, i, x.Top(i), prev)
			}
			prev = x.Top(i)
			if l.depth > 0 {
				exact("Height of a hidden line", x.Height(i), tree.LineHeight(i), new(big.Int))
				continue
			}
			rh := rowH(l, defU)
			lh := new(big.Int).Mul(big.NewInt(rh), big.NewInt(int64(l.rows)))
			exact("Height", x.Height(i), tree.LineHeight(i), lh)
			if x.Rows(i) != l.rows || int64(x.RowHeight(i)) != rh {
				t.Fatalf("seed %d: line %d: Rows %d RowHeight %d, want %d, %d", seed, i, x.Rows(i), x.RowHeight(i), l.rows, rh)
			}
			if l.rows > 0 {
				last := new(big.Int).Add(y, new(big.Int).Mul(big.NewInt(rh), big.NewInt(int64(l.rows-1))))
				exact("RowTop(last)", x.RowTop(i, l.rows-1), tree.RowTop(i, l.rows-1), last)
				if rh > 0 {
					// The queries agree: the first and the last unit of the
					// line are in it, in its first and last row.
					bottom := new(big.Int).Add(y, lh)
					for _, q := range []struct {
						y   int64
						row int
					}{{y.Int64(), 0}, {bottom.Int64() - 1, l.rows - 1}} {
						gl, gr := x.RowAt(Units(q.y))
						p, top, ok := x.At(Units(q.y))
						if gl != i || gr != q.row || !ok || p.Line != i || p.Row != q.row || top != x.RowTop(i, q.row) || x.LineAt(Units(q.y)) != i {
							t.Fatalf("seed %d: y %d is in line %d row %d (Top %d, Height %d); RowAt = %d,%d; At = %+v top %d ok %v", seed, q.y, i, q.row, x.Top(i), x.Height(i), gl, gr, p, top, ok)
						}
						if fp := tree.At(float64(q.y) / 64); fp.Line != i || fp.Row != q.row || fp.Block != 0 {
							t.Fatalf("seed %d: At(%v px) = %+v, want line %d row %d", seed, float64(q.y)/64, fp, i, q.row)
						}
					}
				}
			}
			y.Add(y, lh)
			for _, b := range l.be {
				y.Add(y, big.NewInt(b))
			}
		}
		exact("Total", x.Total(), tree.TotalHeight(), y)
		if y.Cmp(limit) > 0 {
			t.Fatalf("seed %d: an accepted tree is %v units tall, above 2^53", seed, y)
		}
		// At must stay inside the tree and never panic, at any y.
		for _, yy := range []float64{-1, 0, 1, tree.TotalHeight() / 2, tree.TotalHeight(), math.MaxFloat64, math.Inf(1), math.Inf(-1), math.NaN()} {
			p := tree.At(yy)
			if p.Line < 0 || p.Line >= n || p.Row < 0 || (p.Block == 0 && tree.TotalHeight() > 0 && p.Row >= ls[p.Line].rows) {
				t.Fatalf("seed %d: At(%v) = %+v out of range", seed, yy, p)
			}
			if p.Block == 0 && tree.TotalHeight() > 0 && (ls[p.Line].depth > 0 || ls[p.Line].rows == 0) {
				t.Fatalf("seed %d: At(%v) = %+v is a line without height", seed, yy, p)
			}
		}
	}
	if tall == 0 || headers == 0 || accepted == 0 {
		t.Fatalf("the runs met %d refusals for height, %d for a header without rows and %d accepted edits; all three are needed", tall, headers, accepted)
	}
	t.Logf("%d edits accepted, %d refused as too tall, %d for a header without rows", accepted, tall, headers)
}

// ADJUDICATED by review 3: rewritten. The old test built MaxLines lines of
// MaxInt32 rows at MaxHeight and required TotalHeight to be the int64
// maximum: the saturated state that ruling R11 forbids ("Rejected: clamping
// (queries disagreed once sums saturated)"). What it was after, row counts
// that do not overflow at the largest sizes, is kept, on the largest tree
// that can be answered (a default row height of 0, so the height is 0); and
// the tree of the old test must now be refused, at New and at every later
// step that would reach it.
func TestZZReview2MaxEverything(t *testing.T) {
	// The old tree: refused outright, without lines, and out of step.
	old := New(MaxLines, MaxHeight)
	var ee *EditError
	if !errors.As(old.Err(), &ee) || !errors.Is(old.Err(), ErrTooTall) || !ee.OutOfStep || ee.Op != "New" {
		t.Fatalf("New(MaxLines, MaxHeight): Err = %v, want ErrTooTall from New, out of step", old.Err())
	}
	if old.Count() != 0 || old.Rows() != 0 || old.TotalHeight() != 0 {
		t.Fatalf("refused New: %d lines, %d rows, %v px; want none", old.Count(), old.Rows(), old.TotalHeight())
	}
	// "it refuses every later edit", arguments unseen.
	if u := old.Splice(5, 10, 10).Fold(0, MaxLines-1).Unfold(0, MaxLines-1).SetWraps(0, MaxLines-1, math.MaxInt32); u.Count() != 0 || !errors.Is(u.Err(), ErrTooTall) {
		t.Fatalf("edits of a refused New: %d lines, Err %v", u.Count(), u.Err())
	}

	// The largest tree there is: every count at its maximum, nothing tall.
	tree := New(MaxLines, 0).SetWraps(0, MaxLines-1, math.MaxInt32)
	if tree.Err() != nil {
		t.Fatalf("MaxLines lines of MaxInt32 rows of no height: %v", tree.Err())
	}
	if want := MaxLines * math.MaxInt32; tree.Rows() != want {
		t.Fatalf("Rows = %d want %d", tree.Rows(), want)
	}
	if l, r := tree.RowAt(tree.Rows() - 1); l != MaxLines-1 || r != math.MaxInt32-1 {
		t.Fatalf("RowAt(last) = %d,%d", l, r)
	}
	if got := tree.RowOf(MaxLines-1, math.MaxInt32); got != tree.Rows()-1 {
		t.Fatalf("RowOf(last) = %d", got)
	}
	if tree.TotalHeight() != 0 || tree.Exact().Total() != 0 {
		t.Fatalf("total %v", tree.TotalHeight())
	}
	tree.At(1e300)
	// Any height at all for those rows is 2^62 units or more: refused, and
	// the tree is as it was.
	for _, h := range []float64{1.0 / 64, 1e-300, 16, MaxHeight, math.MaxFloat64} {
		u := tree.SetDefaultRowHeight(h)
		if !errors.Is(u.Err(), ErrTooTall) || u.TotalHeight() != 0 || u.DefaultRowHeight() != 0 || u.Rows() != tree.Rows() || u.Count() != MaxLines {
			t.Fatalf("SetDefaultRowHeight(%v) on 2^62 rows: Err %v, total %v, default %v", h, u.Err(), u.TotalHeight(), u.DefaultRowHeight())
		}
	}
	// One line: MaxInt32 rows of 2^22 units (65536 px) are just under 2^53
	// units and exact; a unit more per row is refused.
	if u := tree.SetRowHeight(7, 1<<16); u.Err() != nil || u.Exact().Total() != (1<<31-1)<<22 || u.Exact().Top(8) != u.Exact().Total() || u.Exact().RowTop(7, math.MaxInt32) != (1<<31-2)<<22 {
		t.Fatalf("SetRowHeight(7, 65536) of MaxInt32 rows: Err %v, total %d", u.Err(), u.Exact().Total())
	}
	for _, h := range []float64{1<<16 + 1.0/64, MaxHeight, math.MaxFloat64} {
		if u := tree.SetRowHeight(7, h); !errors.Is(u.Err(), ErrTooTall) || u.TotalHeight() != 0 || u.Line(7).RowHeight != 0 {
			t.Fatalf("SetRowHeight(7, %v) of MaxInt32 rows: Err %v, total %v", h, u.Err(), u.TotalHeight())
		}
	}
	tree = tree.Splice(5, 10, 10).Fold(0, MaxLines-1).Unfold(0, MaxLines-1)
	if tree.Count() != MaxLines || tree.Err() != nil {
		t.Fatalf("count %d, Err %v", tree.Count(), tree.Err())
	}

	// The limit itself: 2^17 rows of MaxHeight are 2^53 units, the tallest
	// window there is, and exact; one unit more is refused.
	top := New(1<<17, MaxHeight)
	if top.Err() != nil || top.Exact().Total() != 1<<53 || top.TotalHeight() != 1<<47 {
		t.Fatalf("2^17 rows of MaxHeight: Err %v, total %d units", top.Err(), top.Exact().Total())
	}
	x := top.Exact()
	if l, r := x.RowAt(1<<53 - 1); l != 1<<17-1 || r != 0 || x.Top(l) != 1<<53-1<<36 || x.Top(1<<17) != 1<<53 {
		t.Fatalf("last unit of the tallest window: line %d row %d, Top %d", l, r, x.Top(l))
	}
	if u, id := top.AddBlock(0, Above, 0, 1.0/64); !errors.Is(u.Err(), ErrTooTall) || id != 0 || u.Exact().Total() != 1<<53 || u.NumBlocks() != 0 {
		t.Fatalf("one unit above 2^53: Err %v, id %d, total %d", u.Err(), id, u.Exact().Total())
	}
	if u := New(1<<17+1, MaxHeight); !errors.Is(u.Err(), ErrTooTall) || u.Count() != 0 {
		t.Fatalf("2^17+1 rows of MaxHeight: Err %v, %d lines", u.Err(), u.Count())
	}
}

// FAILS. Past saturation the documented equalities stop holding silently:
// TotalHeight is "the bottom of the last thing", At(LineTop(i)) is line i,
// and each line "starts at or below the bottom of the one before". With
// 2^28 lines at MaxHeight (reachable by one SetDefaultRowHeight(1e12), since
// the cap is per row, not on the sum) every line past 2^27 reports the same
// top, and At of that top is another line. Expected: an error or a cap that
// keeps the sum representable (MaxHeight * MaxLines * MaxInt32 does not
// fit); actual: silently wrong answers.
func TestZZReview2SaturatedQueriesDisagree(t *testing.T) {
	const n = 1 << 28
	tree := New(n, 16).SetDefaultRowHeight(1e12)
	i := n - 5
	top := tree.LineTop(i)
	if p := tree.At(top); p.Line != i {
		t.Errorf("At(LineTop(%d)) = line %d; LineTop(%d) == LineTop(%d) == %v", i, p.Line, i, i-1000, tree.LineTop(i-1000))
	}
}

// ADJUDICATED by review 3: rewritten. The old test required Tree itself to
// have float64 Top/Height/LineAt/Total, the view's contract before ruling R2
// ("view.Heights uses Units (int64, 1/64 px) and row queries"). It could
// not pass together with zz_review2_model_test.go, which needs those four
// methods to be float32. The contract now, from the package comment: "The
// layout is read in one way, in whole Units, through Exact ... which is the
// text view's Heights interface", and the float64 methods "are the same
// numbers divided by 64, which is exact for every one of them".
//
// Asserted here: Exact has the nine methods of view.Heights, in Units
// (checked by signature, since this package cannot import view), and on the
// tallest window there can be, 2^53 units with sub-pixel rows and a block,
// every float64 answer is the Units answer exactly, also through the
// conversion the view's adapter makes (round(px*64)).
//
// NOT asserted, because it cannot be from here: view.Units is its own named
// type, not rowtree.Units, so tree.Exact() is not assignable to view.Heights
// and the view still goes through float64 (view/wrap.go treeHeights). The
// sentence "which is the text view's Heights interface" is true of the
// method set only. That is for the view's reviewer.
func TestZZReview2HeightsContractIsStale(t *testing.T) {
	var x0 any = New(3, 16).Exact()
	if _, ok := x0.(interface {
		Count() int
		Top(line int) Units
		Height(line int) Units
		LineAt(y Units) int
		Total() Units
		Rows(line int) int
		RowHeight(line int) Units
		RowTop(line, row int) Units
		RowAt(y Units) (line, row int)
	}); !ok {
		t.Fatal("Tree.Exact() does not have the methods of view.Heights in Units")
	}
	// 2^17 lines of MaxHeight but for one, which has three rows of
	// 17.109375 px, and a block that makes up the difference to exactly
	// 2^53 units.
	const n = 1 << 17
	tree := New(n, MaxHeight).SetRowHeight(5, 17.109375).SetWrap(5, 3)
	rest := Units(1<<53) - tree.Exact().Total()
	tree, id := tree.AddBlock(9, Below, 0, rest.Px())
	if tree.Err() != nil || id == 0 || tree.Exact().Total() != 1<<53 {
		t.Fatalf("building the tallest window: Err %v, total %d", tree.Err(), tree.Exact().Total())
	}
	x := tree.Exact()
	units := func(px float64) Units { return Units(math.Round(px * UnitsPerPixel)) } // as view.treeUnits
	if units(tree.TotalHeight()) != x.Total() || float64(tree.Total()) != float64(float32(x.Total().Px())) {
		t.Errorf("TotalHeight %v is not Total %d", tree.TotalHeight(), x.Total())
	}
	for _, i := range []int{0, 1, 4, 5, 6, 9, 10, 11, n / 2, n - 2, n - 1, n} {
		if units(tree.LineTop(i)) != x.Top(i) || tree.LineTop(i) != x.Top(i).Px() {
			t.Errorf("LineTop(%d) = %v px, Top = %d units", i, tree.LineTop(i), x.Top(i))
		}
		if units(tree.LineHeight(i)) != x.Height(i) {
			t.Errorf("LineHeight(%d) = %v px, Height = %d units", i, tree.LineHeight(i), x.Height(i))
		}
		if i == n {
			continue
		}
		if li := tree.Line(i); li.Rows != x.Rows(i) || units(li.RowHeight) != x.RowHeight(i) {
			t.Errorf("Line(%d) = %+v; Rows %d, RowHeight %d", i, li, x.Rows(i), x.RowHeight(i))
		}
		if x.Height(i) != x.RowHeight(i)*Units(x.Rows(i)) {
			t.Errorf("Height(%d) = %d, but %d rows of %d", i, x.Height(i), x.Rows(i), x.RowHeight(i))
		}
		for r := 0; r < x.Rows(i); r++ {
			top := x.RowTop(i, r)
			if top != x.Top(i)+Units(r)*x.RowHeight(i) || units(tree.RowTop(i, r)) != top {
				t.Errorf("RowTop(%d,%d) = %d units, %v px; Top %d, RowHeight %d", i, r, top, tree.RowTop(i, r), x.Top(i), x.RowHeight(i))
			}
			// Each unit of the row is in the row, by every spelling.
			for _, y := range []Units{top, top + x.RowHeight(i) - 1} {
				l, row := x.RowAt(y)
				p := tree.At(y.Px())
				if l != i || row != r || x.LineAt(y) != i || p.Line != i || p.Row != r || p.Block != 0 || p.Dy != (y-top).Px() {
					t.Errorf("y %d is in line %d row %d; RowAt = %d,%d; At(%v px) = %+v", y, i, r, l, row, y.Px(), p)
				}
			}
		}
	}
	// The last unit of the window, and the block.
	if l, r := x.RowAt(1<<53 - 1); l != n-1 || r != 0 || tree.At(tree.TotalHeight()-1.0/64).Line != n-1 {
		t.Errorf("last unit: RowAt = %d,%d", l, r)
	}
	b, _ := tree.Block(id)
	if units(b.Top) != x.Top(9)+x.Height(9) || units(b.Height) != rest || units(b.Top)+rest != x.Top(10) {
		t.Errorf("block %+v; line 9 ends at %d, line 10 starts at %d, block is %d units", b, x.Top(9)+x.Height(9), x.Top(10), rest)
	}
	if p, top, ok := x.At(x.Top(10) - 1); !ok || p.Block != id || top != units(b.Top) || p.Line != 9 {
		t.Errorf("last unit of the block: %+v top %d ok %v", p, top, ok)
	}
}

// FAILS. AnchorAt asks the caller's rowStart about rows that do not exist:
// line 0 row 0 of a tree with no lines, of a tree whose line 0 is the only
// line and has zero rows, and of a tree where nothing has height. A caller
// that indexes its line table with the answer goes out of range; one that
// answers gets HasRowStart for a row that is not there. Expected: rowStart
// is not called (HasRowStart false) when At found no row.
func TestZZReview2AnchorAtAsksForMissingRow(t *testing.T) {
	for name, tree := range map[string]Tree{
		"no lines":           New(0, 16),
		"all lines zero-row": New(4, 16).SetWraps(0, 3, 0),
		"all hidden + zero":  New(4, 16).Fold(0, 3).SetWrap(0, 0),
		"zero default":       New(4, 0),
	} {
		called := false
		a := tree.AnchorAt(10, func(line, row int) (int, bool) {
			called = true
			return 0, true
		})
		rows := 0
		if tree.Count() > 0 {
			rows = tree.Line(0).Rows
		}
		if called && (tree.Count() == 0 || rows == 0) {
			t.Errorf("%s: rowStart(%d,%d) was asked, but that line has %d rows of %d lines; anchor %+v", name, a.Line, a.Row, rows, tree.Count(), a)
		}
	}
}

// FAILS. "Line 0 is never hidden, so every hidden line has a visible
// header somewhere above it" (package comment) and "the view draws the
// fold placeholder at the end of the header's last row". Zero-row lines
// break both: a fold header given zero rows (SetWrap(h, 0), or a SetWraps
// widget range that covers a header) has no row, so the fold has nowhere to
// draw its placeholder and nothing to click to open it. Neither Fold nor
// SetWraps notices.
func TestZZReview2FoldHeaderWithoutRows(t *testing.T) {
	tree := New(10, 16).Fold(2, 6).SetWraps(1, 2, 0) // widget over lines 1..2; 2 is a fold header
	first, _, ok := tree.HiddenRange(4)
	if !ok {
		t.Fatal("line 4 not hidden")
	}
	header := first - 1
	if li := tree.Line(header); li.Rows == 0 {
		t.Errorf("hidden lines %d.. are folded under line %d, which has no row (height %v): no place for the placeholder", first, header, tree.LineHeight(header))
	}
	// And in the other order.
	tree = New(10, 16).SetWrap(0, 0).Fold(0, 9)
	if tree.TotalHeight() == 0 && tree.Count() == 10 {
		t.Errorf("Fold(0,9) on a zero-row line 0: 10 lines, total height 0, Rows %d: the whole window is invisible with no header", tree.Rows())
	}
}

// FAILS. DECISIONS R2: a SetWraps(first,last,0) widget range "stays as it
// is until its lines are set again". A Splice inside the range (another
// actor inserting a line in text the widget stands in for) gives the new
// lines one row each, so text rows appear in the middle of the widget's
// range. Folds handle the same case (new lines between two hidden lines are
// hidden); zero-row ranges do not. Expected: lines inserted strictly
// between two zero-row lines take zero rows, or the doc says the caller
// must re-set after every splice.
func TestZZReview2SpliceInsideZeroRowRange(t *testing.T) {
	tree := New(20, 16).SetWraps(5, 12, 0)
	tree, _ = tree.AddBlock(5, Above, 0, 100)
	before := tree.TotalHeight()
	tree = tree.Splice(8, 0, 2)
	if got := tree.TotalHeight(); got != before {
		t.Errorf("inserting 2 lines inside a zero-row range changed the height %v -> %v (lines 8,9 have %d,%d rows)", before, got, tree.Line(8).Rows, tree.Line(9).Rows)
	}
}

// PASSES: anchors through edits before, at and after, with a caller-kept
// byte table for a paragraph laid out as one flow (zero-row middle lines).
func TestZZReview2AnchorThroughReflow(t *testing.T) {
	// 6 source lines; lines 2..4 are one flow of 5 rows: 2 start in line 2,
	// 0 in line 3, 3 in line 4. Row starts as bytes.
	tree := New(6, 16).SetWrap(2, 2).SetWrap(3, 0).SetWrap(4, 3)
	starts := map[[2]int]int{{2, 0}: 100, {2, 1}: 140, {4, 0}: 230, {4, 1}: 260, {4, 2}: 300}
	rowStart := func(l, r int) (int, bool) { o, ok := starts[[2]int{l, r}]; return o, ok }
	y := tree.RowTop(4, 1) + 5
	a := tree.AnchorAt(y, rowStart)
	if !a.HasRowStart || a.RowStart != 260 || a.Dy != 5 {
		t.Fatalf("anchor %+v", a)
	}
	// Reflow: narrower window, byte 260 is now row 0 of line 3; 4 rows above it.
	tree2 := tree.SetWrap(2, 4).SetWrap(3, 2).SetWrap(4, 4)
	got := tree2.AnchorY(a, func(off int) (int, int, bool) { return 3, 0, off == 260 })
	if want := tree2.RowTop(3, 0) + 5; got != want {
		t.Errorf("AnchorY after reflow = %v want %v", got, want)
	}
	// rowOf answering a line without rows, a hidden line, and out of range: no panic, y is where the line would be.
	tree3 := tree2.Fold(1, 3)
	for _, ans := range [][2]int{{3, 0}, {3, 99}, {-4, -4}, {99, 99}, {2, 0}} {
		yy := tree3.AnchorY(a, func(int) (int, int, bool) { return ans[0], ans[1], true })
		if math.IsNaN(yy) || yy < 0 || yy > tree3.TotalHeight()+5 {
			t.Errorf("AnchorY with rowOf -> %v = %v", ans, yy)
		}
	}
	// An anchor in a block ignores both callbacks.
	tb, id := tree.AddBlock(3, Above, 0, 50)
	ab := tb.AnchorAt(tb.LineTop(3)-10, func(int, int) (int, bool) { t.Error("rowStart asked for a block"); return 0, true })
	if ab.Block != id {
		t.Fatalf("anchor %+v not in block", ab)
	}
	ab.HasRowStart = true
	tb.AnchorY(ab, func(int) (int, int, bool) { t.Error("rowOf asked for a block"); return 0, 0, true })
}
