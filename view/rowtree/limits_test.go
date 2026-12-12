package rowtree

import (
	"errors"
	"math"
	"testing"
)

// The tests here are for the class the second review found open: states
// the package had no answer for. Each is now either impossible or an edit
// that is refused with an error, and none is a number that quietly stops.

// The contract the view reads the tree by (view.Heights, with view.Units
// the same type as Units).
var _ interface {
	Count() int
	Top(line int) Units
	Height(line int) Units
	LineAt(y Units) int
	Total() Units
	Rows(line int) int
	RowHeight(line int) Units
	RowTop(line, row int) Units
	RowAt(y Units) (line, row int)
} = Exact{}

// wantRefused fails unless u is t with a refusal for the reason want.
func wantRefused(tb testing.TB, what string, t, u Tree, want error) {
	tb.Helper()
	defer func() {
		if r := recover(); r != nil {
			tb.Fatalf("%s: %v", what, r)
		}
	}()
	refused(t, u, want)
}

// TestTooTall: no edit makes a window taller than MaxTotalHeight, and so
// no sum in a tree is ever more than 2^53 units. Every way of adding
// height is tried on a tree that is exactly at the limit.
func TestTooTall(t *testing.T) {
	const lines, rowH = 1 << 20, 1 << 27 // 2^47 px
	full := New(lines, rowH)
	if full.Err() != nil || full.TotalHeight() != MaxTotalHeight || full.Exact().Total() != 1<<53 {
		t.Fatalf("a tree at the limit: Err %v, total %v", full.Err(), full.TotalHeight())
	}
	// Room for one block of 40 px, on a line that a fold then hides.
	base := full.Splice(lines-1, 1, 0).SetRowHeight(5, rowH-40)
	base, hid := base.AddBlock(3, Above, 0, 40)
	if base.Err() != nil || base.TotalHeight() != MaxTotalHeight-rowH {
		t.Fatalf("base: Err %v, total %v", base.Err(), base.TotalHeight())
	}
	// Lines 2, 3 and the block hidden, line 9 without rows, and room for
	// one row more.
	folded := base.Fold(1, 3).SetRowHeight(7, 4*rowH+40).SetWrap(9, 0)
	if folded.Err() != nil || folded.TotalHeight() != MaxTotalHeight-rowH {
		t.Fatalf("folded: Err %v, total %v", folded.Err(), folded.TotalHeight())
	}
	for name, edit := range map[string]func(Tree) Tree{
		"Splice":              func(t Tree) Tree { return t.Splice(100, 0, 2) },
		"Splice replace":      func(t Tree) Tree { return t.Splice(100, 3, 5) },
		"Splice header lost":  func(t Tree) Tree { return t.Splice(1, 1, 0) }, // the fold opens: 2 rows and the block show
		"SetWrap":             func(t Tree) Tree { return t.SetWrap(100, 3) },
		"SetWraps":            func(t Tree) Tree { return t.SetWraps(0, lines-2, 2) },
		"SetRowHeight":        func(t Tree) Tree { return t.SetRowHeight(100, 2*rowH+1.0/64) },
		"SetDefaultRowHeight": func(t Tree) Tree { return t.SetDefaultRowHeight(rowH + 200) },
		"the review's zoom":   func(t Tree) Tree { return t.SetDefaultRowHeight(1e12) },
		"ResetWraps":          func(t Tree) Tree { return t.SetRowHeight(9, 2*rowH).ResetWraps() }, // line 9 gets a row
		"Unfold":              func(t Tree) Tree { return t.Unfold(1, 3) },
		"Unhide":              func(t Tree) Tree { return t.Unhide(2) },
		"AddBlock":            func(t Tree) Tree { u, _ := t.AddBlock(50, Below, 0, rowH+1); return u },
		"ResizeBlock": func(t Tree) Tree {
			u, _ := t.AddBlock(50, Below, 0, rowH)
			u, _ = u.ResizeBlock(hid+1, rowH+1)
			return u
		},
		"MoveBlock": func(t Tree) Tree { u, _ := t.SetRowHeight(50, 2*rowH-39).MoveBlock(hid, 60, Below); return u },
	} {
		u := edit(folded)
		if !errors.Is(u.Err(), ErrTooTall) {
			t.Errorf("%s: Err = %v, total %v", name, u.Err(), u.TotalHeight())
			continue
		}
		if tot := u.Exact().Total(); tot > 1<<53 {
			t.Errorf("%s: total %d units", name, tot)
		}
		if p := u.At(u.LineTop(lines - 7)); p.Line != lines-7 || p.Dy != 0 {
			t.Errorf("%s: At(LineTop(%d)) = %+v", name, lines-7, p)
		}
	}
	// The same edits fit when there is room for them.
	if u := folded.Splice(100, 0, 1); u.Err() != nil || u.TotalHeight() != MaxTotalHeight {
		t.Errorf("one more line: Err %v", u.Err())
	}
	if u := folded.SetRowHeight(7, 0).Unfold(1, 3); u.Err() != nil || u.TotalHeight() != MaxTotalHeight-2*rowH {
		t.Errorf("Unfold with room: Err %v, total %v", u.Err(), u.TotalHeight())
	}

	// What comes back from a refused edit.
	one := folded.SetWrap(100, 3)
	wantRefused(t, "SetWrap", folded, one, ErrTooTall)
	if u, id := folded.AddBlock(50, Below, 0, rowH+1); id != 0 || u.lastID != folded.lastID {
		t.Errorf("refused AddBlock gave ID %d", id)
	}
	// A hidden block has no height, so it can be made any size; it is
	// showing it that is refused.
	if u, ok := folded.ResizeBlock(hid, 1e9); !ok || u.Err() != nil || !errors.Is(u.Unfold(1, 3).Err(), ErrTooTall) {
		t.Errorf("ResizeBlock of a hidden block: %v, Err %v", ok, u.Err())
	}
	shown, small := folded.AddBlock(50, Below, 0, 5)
	if u, ok := shown.ResizeBlock(small, 2*rowH); ok || !errors.Is(u.Err(), ErrTooTall) {
		t.Errorf("refused ResizeBlock reported %v, Err %v", ok, u.Err())
	} else if b, _ := u.Block(small); b.Height != 5 {
		t.Errorf("refused ResizeBlock left the block at %v", b.Height)
	}

	// New. The tree it cannot make has no lines, says why, and takes no
	// edits: none of these looks at its arguments.
	none := New(MaxLines, MaxHeight)
	var ee *EditError
	if !errors.As(none.Err(), &ee) || ee.Op != "New" || !ee.OutOfStep || ee.Err != ErrTooTall || none.Count() != 0 {
		t.Fatalf("New(MaxLines, MaxHeight): %d lines, Err %v", none.Count(), none.Err())
	}
	after := none.SetWraps(0, MaxLines-1, math.MaxInt32).Splice(5, 10, 10).Fold(0, MaxLines-1).SetRowHeight(3, 9).Unhide(4).ResetWraps().SetDefaultRowHeight(3)
	after, id := after.AddBlock(7, Below, 0, 5)
	if after.Count() != 0 || id != 0 || after.Err() != none.Err() || after.DefaultRowHeight() != MaxHeight {
		t.Errorf("edits of a tree out of step: %d lines, Err %v", after.Count(), after.Err())
	}

	// The review's case: 2^28 lines, zoomed to a row height that is capped
	// at MaxHeight. The zoom is refused, and every line is still where At
	// finds it.
	big := New(1<<28, 16).SetDefaultRowHeight(1e12)
	if !errors.Is(big.Err(), ErrTooTall) || big.DefaultRowHeight() != 16 {
		t.Fatalf("zoom: Err %v, row height %v", big.Err(), big.DefaultRowHeight())
	}

	// A refused Splice, too, leaves a tree that is out of step and stays
	// as it is; the tree from before it goes on.
	stuck := folded.Splice(100, 0, 2)
	if !errors.As(stuck.Err(), &ee) || !ee.OutOfStep || stuck.Fold(10, 20).Line(15).Hidden || stuck.Splice(0, lines+5, 0).Count() != lines-1 {
		t.Errorf("after a refused Splice: Err %v", stuck.Err())
	}
	if u := one.Fold(10, 20); !u.Line(15).Hidden || u.Err() != one.Err() {
		t.Error("a tree with a refusal that is not out of step takes edits and keeps the error")
	}
	if u := one.Splice(100, 0, 2); !errors.As(u.Err(), &ee) || !ee.OutOfStep || ee.Op != "Splice" {
		t.Errorf("a refused Splice after another refusal: Err %v", u.Err())
	}
	if folded.Err() != nil {
		t.Error("the tree an edit was refused on has an error itself")
	}
}

// TestExactAtTheLimit: with heights that are no round number of anything,
// in a window as tall as the limit allows, every query still agrees with
// every other, in pixels and in units alike.
func TestExactAtTheLimit(t *testing.T) {
	// 2^31 lines of 3800 rows of 17.1 px (1094 units): 8.93e15 units of
	// the 9.007e15 allowed.
	tree := New(MaxLines, 17.1).SetWraps(0, MaxLines-1, 3800)
	tree, id := tree.AddBlock(MaxLines/3, Above, 0, 33.33)
	tree = tree.SetWrap(MaxLines/2, 0).SetRowHeight(MaxLines/2+1, 0.004).Fold(1000, 5000)
	if tree.Err() != nil {
		t.Fatal(tree.Err())
	}
	x := tree.Exact()
	if tot := x.Total(); tot <= 1<<52 || tot > 1<<53 || float64(tot) != tree.TotalHeight()*64 {
		t.Fatalf("total %d units, %v px", tot, tree.TotalHeight())
	}
	for _, i := range []int{0, 1, 999, 1000, 5001, MaxLines / 3, MaxLines/2 - 1, MaxLines/2 + 1, MaxLines/2 + 2, MaxLines - 2, MaxLines - 1} {
		for _, r := range []int{0, 1, 2047, 3799} {
			if !tree.HasRow(i, r) {
				continue
			}
			y := tree.RowTop(i, r)
			if p := tree.At(y); p != (Pos{Line: i, Row: r}) {
				t.Fatalf("At(RowTop(%d, %d)) = %+v", i, r, p)
			}
			h := tree.Line(i).RowHeight
			if p := tree.At(y + h - 1.0/64); p.Line != i || p.Row != r || p.Dy != h-1.0/64 {
				t.Fatalf("At(last unit of row %d, %d) = %+v", i, r, p)
			}
			u := x.RowTop(i, r)
			if float64(u) != y*64 || u != x.Top(i)+Units(r)*x.RowHeight(i) {
				t.Fatalf("RowTop(%d, %d) = %v px, %d units", i, r, y, u)
			}
			if l, w := x.RowAt(u); l != i || w != r {
				t.Fatalf("Exact.RowAt(RowTop(%d, %d)) = %d, %d", i, r, l, w)
			}
			// (Above line MaxLines/3 is its block.)
			if l, w := x.RowAt(u - 1); i > 0 && i != MaxLines/3 && r == 0 && l == i {
				t.Fatalf("Exact.RowAt one unit above line %d = %d, %d", i, l, w)
			}
		}
		if i+1 < MaxLines && x.Top(i+1) < x.Top(i)+x.Height(i) {
			t.Fatalf("line %d starts above the bottom of line %d", i+1, i)
		}
	}
	if b, _ := tree.Block(id); tree.At(b.Top) != (Pos{Line: MaxLines / 3, Block: id}) || b.Top+b.Height != tree.LineTop(MaxLines/3) {
		t.Fatalf("block %+v", b)
	}
	if p, top, ok := x.At(x.Total() - 1); !ok || p.Line != MaxLines-1 || p.Row != 3799 || top != x.Total()-x.RowHeight(MaxLines-1) {
		t.Fatalf("Exact.At(last unit) = %+v, %d", p, top)
	}
	// One more row anywhere does not fit.
	if u := tree.SetWraps(0, MaxLines-1, 3835); !errors.Is(u.Err(), ErrTooTall) {
		t.Fatalf("Err = %v", u.Err())
	}
}

// TestFoldDepthLimit: the fold that would be one too many is refused, not
// forgotten.
func TestFoldDepthLimit(t *testing.T) {
	tree := New(6, 10)
	for range MaxFoldDepth {
		tree = tree.Fold(0, 2)
	}
	if tree.Err() != nil || !tree.Line(2).Hidden {
		t.Fatalf("MaxFoldDepth folds: Err %v", tree.Err())
	}
	over := tree.Fold(0, 4) // lines 1, 2 are at the limit; 3, 4 are not
	wantRefused(t, "Fold", tree, over, ErrFoldDepth)
	if over.Line(3).Hidden {
		t.Fatal("a refused Fold hid some of its lines")
	}
	if tree = tree.Fold(2, 4); tree.Err() != nil || !tree.Line(4).Hidden {
		t.Fatalf("a fold of other lines: Err %v", tree.Err())
	}
	for range MaxFoldDepth - 1 {
		tree = tree.Unfold(0, 2)
	}
	if !tree.Line(1).Hidden {
		t.Fatal("shown one Unfold early")
	}
	if tree = tree.Unfold(0, 2).Unfold(2, 4); tree.Line(1).Hidden || tree.items.Len() != 1 || tree.Err() != nil {
		t.Fatalf("after as many Unfolds: %+v, Err %v", tree.all(), tree.Err())
	}
}

// TestFoldHeaderHasARow: hidden lines are always under a visible line that
// has a row, which is where the fold's placeholder is drawn. Whatever would
// leave them under a line without rows is refused.
func TestFoldHeaderHasARow(t *testing.T) {
	folded := New(12, 16).Fold(2, 6)

	// The header cannot lose its rows, alone or as part of a widget range.
	wantRefused(t, "SetWrap(header, 0)", folded, folded.SetWrap(2, 0), ErrHeaderRows)
	wantRefused(t, "SetWraps over the header", folded, folded.SetWraps(1, 2, 0), ErrHeaderRows)
	// A range that takes in the whole fold has no such problem above the
	// fold, but ends on hidden lines only if a line with rows follows.
	if u := folded.SetWraps(3, 6, 0); u.Err() != nil || u.Line(4).Rows != 0 || !u.Line(4).Hidden {
		t.Fatalf("zero rows on hidden lines: Err %v", u.Err())
	}
	if u := folded.SetWraps(0, 1, 0); u.Err() != nil {
		t.Fatalf("zero rows above the header: Err %v", u.Err())
	}

	// A line without rows cannot become a header.
	rowless := New(12, 16).SetWraps(0, 2, 0)
	wantRefused(t, "Fold under a line without rows", rowless, rowless.Fold(2, 6), ErrHeaderRows)
	wantRefused(t, "Fold under line 0 without rows", rowless, rowless.Fold(0, 11), ErrHeaderRows)
	if u := rowless.Fold(3, 6); u.Err() != nil {
		t.Fatalf("Fold under the next line: Err %v", u.Err())
	}
	// Inside a fold it can be the first line of a deeper one: the header
	// is the line above the whole stretch.
	deeper := folded.SetWrap(4, 0).Fold(4, 5)
	if deeper.Err() != nil {
		t.Fatalf("a fold inside a fold: Err %v", deeper.Err())
	}
	// Opening the outer fold alone would show line 4, without rows, over
	// line 5, still hidden: refused. Unhide shows the whole stretch.
	wantRefused(t, "Unfold of the outer fold", deeper, deeper.Unfold(2, 6), ErrHeaderRows)
	if u := deeper.Unhide(5); u.Err() != nil || u.Rows() != 11 {
		t.Fatalf("Unhide: Err %v, %d rows", u.Err(), u.Rows())
	}
	if u := deeper.Unfold(4, 5).Unfold(2, 6); u.Err() != nil || u.Rows() != 11 {
		t.Fatalf("inner fold first: Err %v, %d rows", u.Err(), u.Rows())
	}

	// A splice cannot do it either: the fold opens when its header goes
	// (decision 9), also when the line above the header has no rows.
	u := folded.SetWrap(1, 0).Splice(2, 1, 0)
	if u.Err() != nil || u.Line(2).Hidden || u.Rows() != 10 {
		t.Fatalf("header deleted under a line without rows: Err %v, %d rows", u.Err(), u.Rows())
	}
	consistent(t, u)
	// The error names the edit.
	var ee *EditError
	if err := folded.SetWraps(1, 2, 0).Err(); !errors.As(err, &ee) || ee.Op != "SetWraps" || ee.OutOfStep || err.Error() != "rowtree: SetWraps: hidden lines under a line without rows" {
		t.Fatalf("Err = %v", err)
	}
}

// TestSpliceAmongLinesWithoutRows: new lines between two lines without
// rows have none, whatever else the splice does and whether or not the
// lines are hidden; anywhere else they have one.
func TestSpliceAmongLinesWithoutRows(t *testing.T) {
	// Lines 3..8 are behind a widget; 10..14 are folded under 9, and 12, 13
	// have no rows inside the fold.
	tree := New(20, 16).SetWraps(3, 8, 0).Fold(9, 14).SetWraps(12, 13, 0)
	tree, _ = tree.AddBlock(3, Above, 0, 100)
	for _, c := range []struct {
		at, del, ins int
		rows         int // of the new lines
		hidden       bool
	}{
		{5, 0, 2, 0, false},
		{4, 3, 1, 0, false}, // lines 3 and 7 are the neighbours
		{4, 4, 1, 0, false}, // 3 and 8
		{3, 0, 1, 1, false}, // line 2 has a row
		{9, 0, 1, 1, false}, // line 9 has a row
		{3, 6, 2, 1, false}, // the whole range replaced
		{4, 5, 2, 1, false}, // line 9 follows
		{0, 0, 3, 1, false},
		{20, 0, 3, 1, false},
		{13, 0, 2, 0, true},  // between 12 and 13, hidden and without rows
		{12, 0, 1, 1, true},  // line 11 has a row
		{13, 1, 1, 1, true},  // line 14 has a row
		{8, 1, 1, 1, false},  // line 9 follows
		{8, 0, 1, 0, false},  // between 7 and 8
		{4, 0, 0, 0, false},  // nothing new
		{2, 1, 1, 1, false},  // line 1 has a row
		{14, 1, 1, 1, false}, // between hidden 13 and visible 15
	} {
		u := tree.Splice(c.at, c.del, c.ins)
		if u.Err() != nil {
			t.Fatalf("Splice(%d, %d, %d): %v", c.at, c.del, c.ins, u.Err())
		}
		for i := c.at; i < c.at+c.ins; i++ {
			if li := u.Line(i); li.Rows != c.rows || li.Hidden != c.hidden {
				t.Errorf("Splice(%d, %d, %d): new line %d is %+v, want %d rows, hidden %v", c.at, c.del, c.ins, i, li, c.rows, c.hidden)
			}
		}
		consistent(t, u)
	}
}

// TestAnchorNeedsARow: AnchorAt asks for the byte of a row only if the row
// is there.
func TestAnchorNeedsARow(t *testing.T) {
	blockOnly, id := New(3, 16).SetWraps(0, 2, 0).AddBlock(1, Above, 0, 30)
	for name, c := range map[string]struct {
		tree Tree
		ask  bool
	}{
		"no lines":               {New(0, 16), false},
		"zero tree":              {Tree{}, false},
		"no line has rows":       {New(4, 16).SetWraps(0, 3, 0), false},
		"line 0 without rows":    {New(4, 16).Fold(1, 3).SetWrap(1, 0).Unhide(1).SetWrap(0, 0).SetDefaultRowHeight(0), false},
		"rows of no height":      {New(4, 0), true}, // line 0 has a row, 0 px tall
		"rows":                   {New(4, 16), true},
		"only a block":           {blockOnly, false},
		"row far below a widget": {New(4, 16).SetWraps(0, 2, 0), true},
	} {
		for _, y := range []float64{-5, 0, 10, 1e9, math.NaN()} {
			asked := false
			a := c.tree.AnchorAt(y, func(line, row int) (int, bool) {
				asked = true
				if !c.tree.HasRow(line, row) {
					t.Errorf("%s: asked for row %d, %d, which is not there", name, line, row)
				}
				return 7, true
			})
			if asked != c.ask || a.HasRowStart != c.ask {
				t.Errorf("%s, y %v: asked %v, anchor %+v", name, y, asked, a)
			}
			want := c.tree.At(y)
			if a.Pos != want && !(math.IsNaN(y) && a.Line == want.Line) {
				t.Errorf("%s, y %v: anchor at %+v, At %+v", name, y, a.Pos, want)
			}
			if got := c.tree.AnchorY(a, func(int) (int, int, bool) { return a.Line, a.Row, true }); got != c.tree.Y(a.Pos) {
				t.Errorf("%s, y %v: AnchorY %v, Y %v", name, y, got, c.tree.Y(a.Pos))
			}
		}
	}
	if a := blockOnly.AnchorAt(10, nil); a.Block != id {
		t.Errorf("anchor %+v, want block %d", a, id)
	}
}
