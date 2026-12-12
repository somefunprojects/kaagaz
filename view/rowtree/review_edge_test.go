package rowtree

import (
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
)

func r1panics(f func()) (msg string) {
	defer func() {
		if r := recover(); r != nil {
			msg = fmt.Sprint(r)
		}
	}()
	f()
	return ""
}

// 5,000,000 lines with fractional heights: float64 queries, and how far
// off the float32 Heights methods are.
func TestReview1FiveMillion(t *testing.T) {
	n := 5_000_000
	if testing.Short() {
		n = 200_000
	}
	for _, h := range []float64{17, 17.1, 16.333} {
		for _, shape := range []string{"plain", "blocks"} {
			tree := New(n, h)
			if shape == "blocks" {
				for i := 0; i < n; i += n / 2000 {
					tree, _ = tree.AddBlock(i, Above, 0, 33.33)
					tree = tree.SetWrap(i+1, 3)
				}
			}
			rng := rand.New(rand.NewPCG(1, 2))
			var wrongLine, wrongLine32, probes int
			var maxDy, maxTop32, maxRound float64
			for k := 0; k < 400000; k++ {
				i := rng.IntN(n)
				if k < 2000 {
					i = n - 1 - k
				}
				probes++
				top := tree.LineTop(i)
				p := tree.At(top)
				if p.Line != i || p.Block != 0 {
					wrongLine++
					// Where it lands instead must still be the same y.
					if d := math.Abs(tree.Y(p) - top); d > maxRound {
						maxRound = d
					}
				}
				if p.Line == i {
					maxDy = max(maxDy, math.Abs(p.Dy))
				}
				top32 := tree.Top(i)
				maxTop32 = max(maxTop32, math.Abs(float64(top32)-top))
				if tree.LineAt(top32) != i {
					wrongLine32++
				}
			}
			t.Logf("h=%v %s: total %.1f px; At(LineTop(i)).Line != i for %d of %d (worst |Y-y| %.3g px); max |Dy| when right %.3g; float32 Top error up to %.2f px; LineAt(Top(i)) != i for %d of %d (%.1f%%); Total() error %.2f px",
				h, shape, tree.TotalHeight(), wrongLine, probes, maxRound, maxDy, maxTop32, wrongLine32, probes, 100*float64(wrongLine32)/float64(probes), math.Abs(float64(tree.Total())-tree.TotalHeight()))
			if wrongLine > 0 {
				t.Errorf("h=%v %s: At(LineTop(i)) is not line i for %d of %d sampled lines (float64 path)", h, shape, wrongLine, probes)
			}
		}
	}
}

// Row counts with the largest wrap count on many lines.
func TestReview1HugeWraps(t *testing.T) {
	const n = 5_000_000
	tree := New(n, 17)
	tree = tree.SetWrap(10, math.MaxInt32).SetWrap(n-1, math.MaxInt32)
	want := n - 2 + 2*math.MaxInt32
	if tree.Rows() != want {
		t.Fatalf("Rows = %d, want %d", tree.Rows(), want)
	}
	if l, r := tree.RowAt(tree.Rows() - 1); l != n-1 || r != math.MaxInt32-1 {
		t.Errorf("RowAt(last) = %d,%d", l, r)
	}
	if got := tree.RowOf(11, 0); got != 10+math.MaxInt32 {
		t.Errorf("RowOf(11) = %d", got)
	}
	y := tree.RowTop(10, math.MaxInt32-1)
	if p := tree.At(y + 1); p.Line != 10 || p.Row != math.MaxInt32-1 {
		t.Errorf("At(last row of huge line) = %+v", p)
	}
	if msg := r1panics(func() { tree.SetWrap(0, math.MaxInt32+1) }); msg == "" {
		t.Error("SetWrap(MaxInt32+1): no panic")
	}
}

// Heights at the edge of what checkHeight lets in.
func TestReview1ExtremeHeights(t *testing.T) {
	tree := New(10, 16)
	for name, f := range map[string]func(){
		"SetRowHeight NaN":    func() { tree.SetRowHeight(0, math.NaN()) },
		"SetRowHeight +Inf":   func() { tree.SetRowHeight(0, math.Inf(1)) },
		"SetRowHeight -Inf":   func() { tree.SetRowHeight(0, math.Inf(-1)) },
		"SetRowHeight neg":    func() { tree.SetRowHeight(0, -0.5) },
		"SetDefault NaN":      func() { tree.SetDefaultRowHeight(math.NaN()) },
		"SetDefault Inf":      func() { tree.SetDefaultRowHeight(math.Inf(1)) },
		"AddBlock NaN":        func() { tree.AddBlock(0, Above, 0, math.NaN()) },
		"AddBlock neg":        func() { tree.AddBlock(0, Above, 0, -1) },
		"ResizeBlock NaN":     func() { tree.ResizeBlock(1, math.NaN()) },
		"ResizeBlock neg":     func() { tree.ResizeBlock(1, -1) },
		"New Inf":             func() { New(3, math.Inf(1)) },
		"New negative height": func() { New(3, -1) },
		"SetWrap negative":    func() { tree.SetWrap(0, -3) },
		"SetWrap line -1":     func() { tree.SetWrap(-1, 2) },
		"SetRowHeight line":   func() { tree.SetRowHeight(10, 2) },
		"Unfold reversed":     func() { tree.Unfold(4, 3) },
		"Fold negative":       func() { tree.Fold(-1, 3) },
		"Unhide line":         func() { tree.Unhide(10) },
		"Splice neg del":      func() { tree.Splice(0, -1, 0) },
		"Splice neg ins":      func() { tree.Splice(0, 0, -1) },
		"Splice at>n":         func() { tree.Splice(11, 0, 0) },
		"MoveBlock side 7":    func() { u, id := tree.AddBlock(0, Above, 0, 1); u.MoveBlock(id, 0, Side(7)) },
	} {
		if r1panics(f) == "" {
			t.Errorf("%s: no panic; documented as an edit that panics on out-of-range arguments", name)
		}
	}

	// Finite but huge: sums overflow to +Inf and then 0*Inf or Inf-Inf
	// gives NaN. Nothing rejects these.
	big := New(10, 16).SetRowHeight(3, math.MaxFloat64).SetRowHeight(4, math.MaxFloat64)
	if tot := big.TotalHeight(); !math.IsInf(tot, 1) {
		t.Logf("total with two MaxFloat64 rows = %v", tot)
	}
	for i := 0; i <= 10; i++ {
		if y := big.LineTop(i); math.IsNaN(y) {
			t.Errorf("hazard: LineTop(%d) is NaN after two MaxFloat64 row heights (total %v)", i, big.TotalHeight())
			break
		}
	}
	if msg := r1panics(func() { big.At(100); big.At(math.Inf(1)); big.At(math.NaN()) }); msg != "" {
		t.Errorf("At panicked on overflowing heights: %s", msg)
	}
	wide := New(10, 16).SetWrap(3, 2).SetRowHeight(3, math.MaxFloat64)
	if y := wide.LineTop(3); math.IsNaN(y) || math.IsInf(y, 0) {
		t.Errorf("hazard: LineTop(3) = %v: a 2-row line of MaxFloat64 rows has Inf height, and 0*Inf is NaN", y)
	}

	// Queries with odd ys never panic and stay in range.
	ok := New(10, 16).SetWrap(2, 3)
	for _, y := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -1e300, 1e300, math.MaxFloat64} {
		var p Pos
		if msg := r1panics(func() { p = ok.At(y) }); msg != "" {
			t.Errorf("At(%v) panicked: %s", y, msg)
		}
		if p.Line < 0 || p.Line >= 10 {
			t.Errorf("At(%v) = %+v", y, p)
		}
		if y > 0 && p.Line != 9 {
			t.Errorf("At(%v).Line = %d, want the last line", y, p.Line)
		}
	}
	if ok.LineAt(float32(math.Inf(1))) != 9 || ok.LineAt(float32(math.Inf(-1))) != 0 {
		t.Error("LineAt(±Inf)")
	}

	// Default row height 0, and a tree in which nothing has height.
	z := ok.SetDefaultRowHeight(0)
	if z.TotalHeight() != 0 || z.At(5) != (Pos{Dy: 5}) || z.LineTop(7) != 0 || z.Rows() != 12 {
		t.Errorf("zero default: total %v At %+v", z.TotalHeight(), z.At(5))
	}
	z, id := z.AddBlock(6, Below, 0, 8)
	if p := z.At(3); p.Block != id || p.Line != 6 || p.Dy != 3 {
		t.Errorf("only a block has height: At(3) = %+v", p)
	}
	z = z.SetRowHeight(8, 5)
	if p := z.At(9); p.Line != 8 || p.Dy != 1 {
		t.Errorf("At(9) = %+v", p)
	}
	// -0 is "default", and must not make a second run.
	nz := New(4, 16).SetRowHeight(1, math.Copysign(0, -1))
	if nz.items.Len() != 1 {
		t.Errorf("-0 row height split the run: %+v", nz.all())
	}
}

// Out-of-range arguments on queries: documented to clamp.
func TestReview1QueryClamps(t *testing.T) {
	tree := New(6, 10).SetWrap(2, 3).Fold(3, 4)
	tree, id := tree.AddBlock(5, Below, 0, 7)
	for _, line := range []int{math.MinInt, -1, 6, 7, math.MaxInt} {
		for _, row := range []int{math.MinInt, -1, 0, 99, math.MaxInt} {
			if msg := r1panics(func() {
				tree.LineTop(line)
				tree.RowTop(line, row)
				tree.LineHeight(line)
				tree.RowOf(line, row)
				tree.Top(line)
				tree.Height(line)
				tree.HiddenRange(line)
				tree.Y(Pos{Line: line, Row: row})
				tree.Y(Pos{Line: line, Row: row, Block: id + 5})
				for range tree.BlocksOn(line, row) {
				}
				for range tree.BlocksOn(row, line) {
				}
			}); msg != "" {
				t.Errorf("query with line %d row %d panicked: %s", line, row, msg)
			}
		}
	}
	total := tree.TotalHeight()
	if tree.LineTop(6) != total || tree.LineTop(math.MaxInt) != total || tree.RowTop(99, 5) != total {
		t.Errorf("past-the-end tops: %v %v, total %v", tree.LineTop(6), tree.LineTop(math.MaxInt), total)
	}
	// LineTop past the end is TotalHeight, which is below the last line's
	// Below block; documented.
	if tree.LineTop(-3) != 0 || tree.RowOf(-3, 2) != 0 || tree.RowOf(99, 0) != tree.Rows() {
		t.Error("clamps")
	}
	for _, r := range []int{math.MinInt, -1, tree.Rows(), math.MaxInt} {
		l, w := tree.RowAt(r)
		if r < 0 && (l != 0 || w != 0) || r > 0 && (l != 5 || w != 0) {
			t.Errorf("RowAt(%d) = %d,%d", r, l, w)
		}
	}
	// Empty trees.
	var zero Tree
	if msg := r1panics(func() {
		zero.At(3)
		zero.LineTop(0)
		zero.RowTop(0, 0)
		zero.RowAt(0)
		zero.RowOf(0, 0)
		zero.HiddenRange(0)
		zero.LineAt(4)
		zero.Y(Pos{Line: 3, Row: 2, Dy: 1})
		zero.Block(1)
		zero.RemoveBlock(1)
		zero.ResizeBlock(1, 3)
		zero.ResetWraps()
		zero.Splice(0, 0, 0)
		for range zero.BlocksOn(0, 10) {
		}
	}); msg != "" {
		t.Errorf("zero tree: %s", msg)
	}
	// Documented: "It reports false, changing nothing, if there is no such
	// block." But the line is checked first, so on an empty tree MoveBlock
	// of an unknown ID cannot report false for any line.
	if msg := r1panics(func() { zero.MoveBlock(1, 0, Above) }); msg != "" {
		t.Logf("NOTE (hazard): MoveBlock(unknown id) on an empty tree panics instead of reporting false: %s", msg)
	}
}

// Blocks that outlive every line (DECISIONS 14), then get lines again.
func TestReview1BlocksWithoutLines(t *testing.T) {
	tree := New(3, 10)
	var a, b, c, d BlockID
	tree, a = tree.AddBlock(2, Above, 5, 1)
	tree, b = tree.AddBlock(0, Below, 0, 2)
	tree, c = tree.AddBlock(1, Above, -1, 4)
	tree, d = tree.AddBlock(1, Below, 9, 8)
	empty := tree.Splice(0, 3, 0)
	if empty.Count() != 0 || empty.NumBlocks() != 4 || empty.TotalHeight() != 15 {
		t.Fatalf("count %d blocks %d total %v", empty.Count(), empty.NumBlocks(), empty.TotalHeight())
	}
	var order []BlockID
	for x := range empty.BlocksOn(0, 0) {
		order = append(order, x.ID)
	}
	if fmt.Sprint(order) != fmt.Sprint([]BlockID{c, a, b, d}) {
		t.Errorf("stacked order = %v, want Above ones first by (Order, ID): %v", order, []BlockID{c, a, b, d})
	}
	// Block ops still work without lines.
	e2, ok := empty.ResizeBlock(a, 100)
	if x, _ := e2.Block(a); !ok || x.Height != 100 || e2.TotalHeight() != 114 {
		t.Errorf("resize without lines: %+v", x)
	}
	e3, ok := empty.RemoveBlock(c)
	if !ok || e3.NumBlocks() != 3 {
		t.Error("remove without lines")
	}
	if _, ok := e3.RemoveBlock(c); ok {
		t.Error("double remove reported true")
	}
	if p := empty.At(6); p.Block != b || p.Dy != 1 {
		t.Errorf("At(6) on blocks only = %+v", p)
	}
	// Lines come back: Above blocks to the first, Below to the last.
	back := empty.Splice(0, 0, 3)
	for _, w := range []struct {
		id   BlockID
		line int
		side Side
	}{{a, 0, Above}, {c, 0, Above}, {b, 2, Below}, {d, 2, Below}} {
		if x, _ := back.Block(w.id); x.Line != w.line || x.Side != w.side {
			t.Errorf("block %d on %d %v, want %d %v", w.id, x.Line, x.Side, w.line, w.side)
		}
	}
	// A deletion and insertion in one step, of everything.
	re := tree.Splice(0, 3, 1)
	for _, w := range []struct {
		id   BlockID
		side Side
	}{{a, Above}, {c, Above}, {b, Below}, {d, Below}} {
		if x, _ := re.Block(w.id); x.Line != 0 || x.Side != w.side {
			t.Errorf("replace all: block %d on %d %v", w.id, x.Line, x.Side)
		}
	}
}

// Each new block sorts before the previous one on the same line, which
// exhausts the label gap and forces relabels. Lookups must stay right.
func TestReview1RelabelStorm(t *testing.T) {
	tree := New(50, 10)
	type rec struct {
		id    BlockID
		line  int
		side  Side
		order int
	}
	var recs []rec
	// Some blocks elsewhere first, so that the gap is bounded on both
	// sides and the relabel has bystanders.
	for _, line := range []int{0, 10, 20, 30, 49} {
		var id BlockID
		tree, id = tree.AddBlock(line, Below, 0, 1)
		recs = append(recs, rec{id, line, Below, 0})
	}
	snap := tree
	snapDump := r1dump(tree)
	for k := 0; k < 3000; k++ {
		line, side := 20, Above
		if k%5 == 4 {
			line, side = 20+k%3, Below
		}
		var id BlockID
		tree, id = tree.AddBlock(line, side, -k, 1)
		recs = append(recs, rec{id, line, side, -k})
		if k%97 == 0 || k > 2950 {
			for _, r := range recs {
				b, ok := tree.Block(r.id)
				if !ok || b.ID != r.id || b.Line != r.line || b.Side != r.side || b.Order != r.order {
					t.Fatalf("after %d inserts: Block(%d) = %+v,%v want line %d %v order %d", k+1, r.id, b, ok, r.line, r.side, r.order)
				}
			}
		}
	}
	if r1dump(snap) != snapDump {
		t.Fatal("snapshot changed by relabels")
	}
	var prev Block
	n := 0
	for b := range tree.BlocksOn(20, 20) {
		if n > 0 && b.Side == prev.Side && (b.Order < prev.Order || b.Order == prev.Order && b.ID < prev.ID) {
			t.Fatalf("order broken: %+v after %+v", b, prev)
		}
		if n > 0 && b.Top < prev.Top {
			t.Fatalf("tops not increasing")
		}
		prev = b
		n++
	}
	var last uint64
	for _, it := range tree.all() {
		if it.isBlock() {
			if it.label <= last {
				t.Fatalf("labels not increasing")
			}
			last = it.label
		}
	}
	// Remove them all in a scrambled order; double removes report false.
	rng := rand.New(rand.NewPCG(3, 3))
	rng.Shuffle(len(recs), func(i, j int) { recs[i], recs[j] = recs[j], recs[i] })
	for _, r := range recs {
		var ok bool
		if tree, ok = tree.RemoveBlock(r.id); !ok {
			t.Fatalf("RemoveBlock(%d) = false", r.id)
		}
		if _, ok = tree.RemoveBlock(r.id); ok {
			t.Fatalf("second RemoveBlock(%d) = true", r.id)
		}
		if _, ok = tree.MoveBlock(r.id, 3, Above); ok {
			t.Fatalf("MoveBlock of removed %d = true", r.id)
		}
		if _, ok = tree.ResizeBlock(r.id, 3); ok {
			t.Fatalf("ResizeBlock of removed %d = true", r.id)
		}
	}
	// An undone edit returns the tree to its old size (DECISIONS 2).
	if tree.items.Len() != 1 || tree.NumBlocks() != 0 || tree.TotalHeight() != 500 {
		t.Errorf("after removing everything: %d items, %d blocks, total %v", tree.items.Len(), tree.NumBlocks(), tree.TotalHeight())
	}
	// IDs are not reused.
	_, id := tree.AddBlock(0, Above, 0, 1)
	if int(id) != len(recs)+1 {
		t.Errorf("next ID = %d, want %d", id, len(recs)+1)
	}
}

// Fold depth is a uint16 that saturates: what does the 65536th fold do,
// and does Unfold then get back out?
func TestReview1FoldDepthSaturation(t *testing.T) {
	tree := New(4, 10)
	for i := 0; i < 70000; i++ {
		tree = tree.Fold(0, 2)
	}
	for i := 0; i < 70000; i++ {
		tree = tree.Unfold(0, 2)
	}
	if tree.Line(1).Hidden || tree.items.Len() != 1 {
		t.Errorf("70000 folds then 70000 unfolds: %+v", tree.all())
	}
	tree = New(4, 10)
	for i := 0; i < 70000; i++ {
		tree = tree.Fold(0, 2)
	}
	for i := 0; i < 65535; i++ {
		tree = tree.Unfold(0, 2)
	}
	if !tree.Line(1).Hidden {
		t.Logf("NOTE (hazard): after 70000 Folds, 65535 Unfolds show the lines: depth saturates at 65535, so 4465 folds are forgotten")
	}
}

// Targeted fold rules from doc.go / DECISIONS 7-9.
func TestReview1FoldRules(t *testing.T) {
	hid := func(t Tree) string {
		s := ""
		for i := 0; i < t.Count(); i++ {
			if t.Line(i).Hidden {
				s += "h"
			} else {
				s += "."
			}
		}
		return s
	}
	base := New(10, 10).Fold(2, 5).Fold(3, 4).Fold(7, 9)
	for _, c := range []struct {
		name string
		t    Tree
		want string
	}{
		{"base", base, "...hhh..hh"},
		{"unfold outer keeps inner", base.Unfold(2, 5), "....h...hh"},
		{"unfold inner keeps outer", base.Unfold(3, 4), "...hhh..hh"},
		{"mismatched unfold", base.Unfold(0, 9), "....h....."},
		{"unhide opens all depths", base.Unhide(4), "........hh"},
		{"header deleted", base.Splice(2, 1, 0), ".......hh"},
		{"header replaced", base.Splice(2, 1, 1), "........hh"},
		{"header and part of fold deleted", base.Splice(1, 3, 0), ".....hh"},
		{"line above header deleted", base.Splice(1, 1, 0), "..hhh..hh"},
		{"hidden line deleted", base.Splice(4, 1, 0), "...hh..hh"},
		{"insert between hidden", base.Splice(4, 0, 2), "...hhhhh..hh"},
		{"insert after header", base.Splice(3, 0, 1), "....hhh..hh"},
		{"insert after last hidden", base.Splice(6, 0, 1), "...hhh...hh"},
		{"fold to the end, tail deleted", base.Splice(8, 2, 0), "...hhh.."},
		{"append after hidden tail", base.Splice(10, 0, 1), "...hhh..hh."},
		{"delete first lines up to hidden", base.Splice(0, 3, 0), ".....hh"},
		{"fold of one line", base.Fold(6, 6), "...hhh..hh"},
		{"fold whole file", New(5, 10).Fold(0, 4), ".hhhh"},
		{"delete line 0 of whole-file fold", New(5, 10).Fold(0, 4).Splice(0, 1, 0), "...."},
		{"delete all visible", New(5, 10).Fold(0, 4).Splice(0, 1, 3), "......."},
	} {
		if got := hid(c.t); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
		if c.t.Count() > 0 && c.t.Line(0).Hidden {
			t.Errorf("%s: line 0 hidden", c.name)
		}
	}
	// Inserted between hidden lines: the smaller depth.
	in := base.Splice(4, 0, 1) // between depth 1 (line 3) and depth 2 (line 4): depth 1
	if got := in.Unfold(2, 6); hid(got) != ".....h...hh" {
		t.Errorf("new line between depth 1 and depth 2: after one unfold %s", hid(got))
	}
	in = base.Splice(5, 0, 1) // between depth 2 (line 4) and depth 1 (line 5): depth 1
	if got := in.Unfold(2, 6); hid(got) != "....h....hh" {
		t.Errorf("new line between depth 2 and depth 1: after one unfold %s", hid(got))
	}
	// Blocks on hidden lines take no height and come back.
	b := New(6, 10)
	b, id := b.AddBlock(3, Above, 0, 25)
	b, id2 := b.AddBlock(3, Below, 0, 5)
	f := b.Fold(1, 4)
	x, _ := f.Block(id)
	x2, _ := f.Block(id2)
	if !x.Hidden || !x2.Hidden || x.Height != 25 || f.TotalHeight() != 30 || x.Top != 20 || x2.Top != 20 {
		t.Errorf("hidden blocks: %+v %+v total %v", x, x2, f.TotalHeight())
	}
	if p := f.At(20); p.Block != 0 || p.Line != 5 {
		t.Errorf("At(20) = %+v", p)
	}
	u := f.Unfold(1, 4)
	if r1dump(u) != r1dump(b) {
		t.Errorf("fold+unfold is not the identity")
	}
	// A hidden block's line is deleted: the block moves to a visible
	// line and must show.
	g := f.Splice(2, 3, 0) // lines 2..4 hidden, removed; line 1 header and 5 remain
	x, _ = g.Block(id)
	x2, _ = g.Block(id2)
	if x.Hidden || x2.Hidden || x.Line != 2 || x.Side != Above || x2.Line != 1 || x2.Side != Below || g.TotalHeight() != 60 {
		t.Errorf("blocks of deleted hidden lines: %+v %+v total %v", x, x2, g.TotalHeight())
	}
}
