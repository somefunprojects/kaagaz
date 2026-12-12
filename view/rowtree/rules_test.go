package rowtree

import (
	"errors"
	"math"
	"runtime"
	"slices"
	"testing"
)

// where returns "line/side" of each block in id order, for compact
// expectations.
func where(t Tree, ids ...BlockID) []Block {
	var out []Block
	for _, id := range ids {
		b, _ := t.Block(id)
		out = append(out, Block{ID: b.ID, Line: b.Line, Side: b.Side})
	}
	return out
}

// TestBlocksSurviveDeletion spells out where blocks go when their line is
// removed.
func TestBlocksSurviveDeletion(t *testing.T) {
	tree := New(10, 20)
	tree, a := tree.AddBlock(4, Above, 0, 30)
	tree, b := tree.AddBlock(5, Below, 0, 50)

	for _, c := range []struct {
		name         string
		at, del, ins int
		want         []Block
	}{
		{"deleted: Above to the line after the gap, Below to the line before", 3, 4, 0,
			[]Block{{ID: a, Line: 3, Side: Above}, {ID: b, Line: 2, Side: Below}}},
		{"replaced: Above on top of the new lines, Below under them", 3, 4, 2,
			[]Block{{ID: a, Line: 3, Side: Above}, {ID: b, Line: 4, Side: Below}}},
		{"deleted to the end: both below the last line left", 2, 8, 0,
			[]Block{{ID: a, Line: 1, Side: Below}, {ID: b, Line: 1, Side: Below}}},
		{"deleted from the start: both above the first line left", 0, 7, 0,
			[]Block{{ID: a, Line: 0, Side: Above}, {ID: b, Line: 0, Side: Above}}},
		{"start replaced: sides kept", 0, 7, 1,
			[]Block{{ID: a, Line: 0, Side: Above}, {ID: b, Line: 0, Side: Below}}},
		{"lines kept: nothing moves", 6, 2, 0,
			[]Block{{ID: a, Line: 4, Side: Above}, {ID: b, Line: 5, Side: Below}}},
		{"lines above removed: blocks follow their lines", 0, 2, 5,
			[]Block{{ID: a, Line: 7, Side: Above}, {ID: b, Line: 8, Side: Below}}},
	} {
		got := tree.Splice(c.at, c.del, c.ins)
		if !slices.Equal(where(got, a, b), c.want) {
			t.Errorf("%s: %+v", c.name, where(got, a, b))
		}
		if got.NumBlocks() != 2 {
			t.Errorf("%s: %d blocks", c.name, got.NumBlocks())
		}
	}

	// No lines left at all: the blocks stay, and their height with them.
	empty := tree.Splice(0, 10, 0)
	if empty.Count() != 0 || empty.NumBlocks() != 2 || empty.TotalHeight() != 80 {
		t.Fatalf("empty: %d lines, %d blocks, %v px", empty.Count(), empty.NumBlocks(), empty.TotalHeight())
	}
	if got := empty.At(40); got != (Pos{Dy: 10, Block: b}) {
		t.Fatalf("At in an empty window = %+v", got)
	}
	// They attach to the next lines to arrive.
	back := empty.Splice(0, 0, 3)
	want := []Block{{ID: a, Line: 0, Side: Above}, {ID: b, Line: 2, Side: Below}}
	if !slices.Equal(where(back, a, b), want) {
		t.Fatalf("after lines return: %+v", where(back, a, b))
	}
}

// TestMovedBlocksMergeInOrder: blocks arriving on a line take their place
// by (Order, ID) among those already there.
func TestMovedBlocksMergeInOrder(t *testing.T) {
	tree := New(10, 20)
	var ids [4]BlockID
	tree, ids[0] = tree.AddBlock(2, Below, 5, 1)
	tree, ids[1] = tree.AddBlock(4, Below, 9, 1)
	tree, ids[2] = tree.AddBlock(5, Below, 1, 1)
	tree, ids[3] = tree.AddBlock(2, Below, 5, 1)
	tree = tree.Splice(3, 4, 0)
	var got []BlockID
	for b := range tree.BlocksOn(2, 2) {
		got = append(got, b.ID)
	}
	if want := []BlockID{ids[2], ids[0], ids[3], ids[1]}; !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
}

func hidden(t Tree) []int {
	var out []int
	for i := range t.Count() {
		if t.Line(i).Hidden {
			out = append(out, i)
		}
	}
	return out
}

func TestFolds(t *testing.T) {
	tree := New(20, 10)
	folded := tree.Fold(5, 9)
	if got := hidden(folded); !slices.Equal(got, []int{6, 7, 8, 9}) {
		t.Fatalf("hidden %v", got)
	}
	// The header keeps its row; the fold adds none.
	if folded.Rows() != 16 || folded.TotalHeight() != 160 || folded.LineTop(10) != 60 {
		t.Fatalf("rows %d, height %v, line 10 at %v", folded.Rows(), folded.TotalHeight(), folded.LineTop(10))
	}
	// Hidden lines keep what they had.
	wrapped := tree.SetWrap(7, 3).Fold(5, 9).Unfold(5, 9)
	if wrapped.Line(7).Rows != 3 || wrapped.TotalHeight() != 220 {
		t.Fatal("a fold lost a wrap count")
	}
	// Folds nest: the inner one survives the outer being opened.
	nested := tree.Fold(6, 8).Fold(5, 9).Unfold(5, 9)
	if got := hidden(nested); !slices.Equal(got, []int{7, 8}) {
		t.Fatalf("after unfolding the outer fold, hidden %v", got)
	}
	// A block on a hidden line is kept without height.
	withBlock, id := tree.AddBlock(7, Below, 0, 50)
	withBlock = withBlock.Fold(5, 9)
	if b, _ := withBlock.Block(id); !b.Hidden || b.Height != 50 || withBlock.TotalHeight() != 160 {
		t.Fatalf("block in a fold: %+v, total %v", b, withBlock.TotalHeight())
	}

	for _, c := range []struct {
		name         string
		at, del, ins int
		want         []int
	}{
		{"hidden lines removed: the fold shrinks", 7, 2, 0, []int{6, 7}},
		{"lines put inside: hidden too", 8, 0, 2, []int{6, 7, 8, 9, 10, 11}},
		{"lines put after the header: visible", 6, 0, 2, []int{8, 9, 10, 11}},
		{"lines put after the fold: visible", 10, 0, 2, []int{6, 7, 8, 9}},
		{"header removed: the rest shows", 5, 1, 0, nil},
		{"header and some hidden lines removed: the rest shows", 3, 5, 1, nil},
		{"header replaced: the rest shows", 5, 1, 1, nil},
		{"whole fold removed", 5, 5, 0, nil},
		{"line above the header removed: fold intact", 4, 1, 0, []int{5, 6, 7, 8}},
	} {
		if got := hidden(folded.Splice(c.at, c.del, c.ins)); !slices.Equal(got, c.want) {
			t.Errorf("%s: hidden %v, want %v", c.name, got, c.want)
		}
	}
}

// TestRelabel narrows one gap between labels until none is left: every
// new block sorts before all earlier ones on the same line, behind a fixed
// block above them.
func TestRelabel(t *testing.T) {
	tree := New(10, 20)
	tree, first := tree.AddBlock(2, Above, 0, 1)
	ids := []BlockID{first}
	for i := range 200 {
		var id BlockID
		tree, id = tree.AddBlock(5, Above, -i, 1)
		ids = append(ids, id)
	}
	for _, id := range ids {
		if _, ok := tree.Block(id); !ok {
			t.Fatalf("block %d lost", id)
		}
	}
	last := uint64(0)
	for _, it := range tree.all() {
		if it.isBlock() {
			if it.label <= last {
				t.Fatalf("labels out of order")
			}
			last = it.label
		}
	}
	if b, _ := tree.Block(ids[200]); b.Top != tree.LineTop(4)+20 {
		t.Fatalf("newest block at %v", b.Top)
	}
}

func TestZoomIsFree(t *testing.T) {
	tree := New(1000, 16).SetWrap(10, 3).SetRowHeight(20, 40)
	tree, _ = tree.AddBlock(30, Above, 0, 100)
	zoomed := tree.SetDefaultRowHeight(32)
	// 1002 default rows double; the custom line and the block do not.
	if got, want := zoomed.TotalHeight(), 1001.0*32+40+100; got != want {
		t.Fatalf("total %v, want %v", got, want)
	}
	if tree.TotalHeight() != 1001.0*16+40+100 {
		t.Fatal("the old snapshot changed")
	}
}

// TestPlainFileIsTiny: five million plain lines cost less than a kilobyte,
// and stay that way through an edit that is undone.
func TestPlainFileIsTiny(t *testing.T) {
	// What one tree holds is measured over many, so that whatever else
	// the collector frees meanwhile is noise: one leaf with room for 16
	// items, and the root's totals.
	const many = 4096
	trees := make([]Tree, many)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for i := range trees {
		trees[i] = New(5_000_000, 20)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	held := (int64(after.HeapAlloc) - int64(before.HeapAlloc)) / many
	t.Logf("a plain 5M-line tree holds %d bytes", held)
	if held >= 1024 {
		t.Errorf("a plain 5M-line tree holds %d bytes", held)
	}
	keep := trees[0]
	runtime.KeepAlive(trees)
	edited := keep.SetWrap(2_500_000, 3).Splice(1_000_000, 10, 0).Splice(1_000_000, 0, 10).SetWrap(2_500_000, 1)
	if edited.items.Len() != 1 {
		t.Errorf("%d nodes after edits that cancel out", edited.items.Len())
	}
	// float64 keeps sub-pixel positions at the far end, where float32
	// cannot.
	y := keep.LineTop(4_999_999) + 7.25
	if p := keep.At(y); p != (Pos{Line: 4_999_999, Dy: 7.25}) {
		t.Errorf("At near the end = %+v", p)
	}
}

func TestPanics(t *testing.T) {
	tree := New(5, 10)
	for name, f := range map[string]func(){
		"New negative":         func() { New(-1, 10) },
		"New NaN":              func() { New(1, math.NaN()) },
		"Splice past end":      func() { tree.Splice(3, 3, 0) },
		"Splice negative":      func() { tree.Splice(-1, 0, 1) },
		"SetWrap negative":     func() { tree.SetWrap(0, -1) },
		"Splice overflow":      func() { tree.Splice(1, math.MaxInt, 0) },
		"SetWraps reversed":    func() { tree.SetWraps(3, 2, 1) },
		"SetWraps past end":    func() { tree.SetWraps(3, 5, 1) },
		"MoveBlock side":       func() { u, id := tree.AddBlock(0, Above, 0, 1); u.MoveBlock(id, 0, Side(2)) },
		"ResizeBlock -Inf":     func() { tree.ResizeBlock(9, math.Inf(-1)) },
		"SetWrap line":         func() { tree.SetWrap(5, 1) },
		"SetRowHeight neg":     func() { tree.SetRowHeight(0, -1) },
		"Fold reversed":        func() { tree.Fold(3, 2) },
		"Fold past end":        func() { tree.Fold(3, 5) },
		"AddBlock line":        func() { tree.AddBlock(5, Above, 0, 1) },
		"AddBlock side":        func() { tree.AddBlock(0, Side(2), 0, 1) },
		"AddBlock Inf":         func() { tree.AddBlock(0, Above, 0, math.Inf(1)) },
		"MoveBlock line":       func() { tree.MoveBlock(1, -1, Above) },
		"Line out of range":    func() { tree.Line(5) },
		"SetDefault negative":  func() { tree.SetDefaultRowHeight(-2) },
		"AddBlock on no lines": func() { New(0, 10).AddBlock(0, Above, 0, 1) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			f()
		}()
	}
}

// More than MaxLines lines is a refusal (ruling R17), not a panic as it was
// in the first round: a text can have that many lines.
func TestTooManyLines(t *testing.T) {
	tree := New(5, 10)
	if u := tree.Splice(0, 0, MaxLines-4); !errors.Is(u.Err(), ErrTooManyLines) || u.Count() != 5 {
		t.Errorf("Splice past MaxLines: %d lines, Err %v", u.Count(), u.Err())
	} else if v := u.SetWrap(0, 3); v.Rows() != 5 {
		t.Errorf("an edit after a refused Splice was applied")
	}
	if u := tree.Splice(0, 0, MaxLines-5); u.Err() != nil || u.Count() != MaxLines {
		t.Errorf("Splice up to MaxLines: %d lines, Err %v", u.Count(), u.Err())
	}
	var ee *EditError
	if u := New(MaxLines+1, 10); !errors.Is(u.Err(), ErrTooManyLines) || !errors.As(u.Err(), &ee) || !ee.OutOfStep || u.Count() != 0 {
		t.Errorf("New(MaxLines+1): %d lines, Err %v", u.Count(), u.Err())
	}
}

// The zero Tree is an empty window.
func TestZero(t *testing.T) {
	var tree Tree
	agree(t, tree, newModel(0, 0))
	tree = tree.SetDefaultRowHeight(16).Splice(0, 0, 3)
	agree(t, tree, newModel(3, 16))
}

func TestOutOfRangeQueries(t *testing.T) {
	tree := New(5, 10).Fold(1, 3)
	tree, _ = tree.AddBlock(0, Above, 0, 5)
	tree, _ = tree.AddBlock(4, Below, 0, 5)
	if tree.LineHeight(-1) != 0 || tree.LineTop(-1) != 5 || tree.RowOf(-1, 0) != 0 {
		t.Error("negative line")
	}
	if _, _, ok := tree.HiddenRange(-1); ok {
		t.Error("HiddenRange(-1)")
	}
	if _, _, ok := tree.HiddenRange(5); ok {
		t.Error("HiddenRange(5)")
	}
	for range tree.BlocksOn(0, 4) {
		break // stopping early must be safe
	}
}

// TestHeightsAreOnAGrid: heights are kept in 1/64 px. What goes in is
// rounded once, and everything that comes out is exact from then on.
func TestHeightsAreOnAGrid(t *testing.T) {
	tree := New(1000, 17.1)
	if got := tree.DefaultRowHeight(); got != 17.09375 {
		t.Fatalf("17.1 stored as %v", got)
	}
	if got := tree.LineTop(999); got != 999*17.09375 {
		t.Fatalf("LineTop(999) = %v", got)
	}
	// A positive height stays positive, so a line cannot vanish by
	// rounding; zero means "the default" for a row and "no height" for a
	// block.
	tiny := tree.SetRowHeight(3, 1e-12)
	if got := tiny.Line(3).RowHeight; got != 1.0/64 {
		t.Fatalf("tiny row height stored as %v", got)
	}
	// Enormous heights are capped, not rejected, and nothing overflows.
	huge := tree.SetRowHeight(3, math.MaxFloat64).SetWrap(3, 1000)
	huge, id := huge.AddBlock(5, Above, 0, 1e300)
	if got := huge.Line(3).RowHeight; got != MaxHeight {
		t.Fatalf("huge row height stored as %v", got)
	}
	if b, _ := huge.Block(id); b.Height != MaxHeight {
		t.Fatalf("huge block stored as %v", b.Height)
	}
	consistent(t, huge)
	// A window past what 1/64 px can count exactly is not made at all.
	// This used to be a tree whose ys stopped growing at the int64 maximum
	// (the second review: every line past the point reported the same top
	// and At found another line there). Now the edit that would make it is
	// refused; see TestTooTall.
	absurd := New(MaxLines, 16).SetWraps(0, MaxLines-1, math.MaxInt32)
	if !errors.Is(absurd.Err(), ErrTooTall) {
		t.Fatalf("Err = %v", absurd.Err())
	}
	if got, want := absurd.Rows(), MaxLines; got != want {
		t.Fatalf("Rows = %d, want %d: the refused edit changed the tree", got, want)
	}
	if a, b := absurd.LineTop(MaxLines/2), absurd.TotalHeight(); a != float64(MaxLines/2)*16 || b != MaxLines*16 {
		t.Fatalf("LineTop %v, total %v", a, b)
	}
	if p := absurd.At(1e30); p.Line != MaxLines-1 {
		t.Fatalf("At past the end = %+v", p)
	}
}

// TestLinesWithoutRows: a line with zero wrap rows has no height but is
// not folded: its blocks show, deleting the line above it does nothing to
// it, and it is not part of anybody's hidden range.
func TestLinesWithoutRows(t *testing.T) {
	tree := New(10, 20)
	// A widget stands in for lines 3..6, the first of them included.
	tree, widget := tree.AddBlock(3, Above, 0, 120)
	tree = tree.SetWraps(3, 6, 0)
	tree, thread := tree.AddBlock(5, Below, 0, 40)
	if tree.Rows() != 6 || tree.TotalHeight() != 6*20+120+40 {
		t.Fatalf("rows %d, total %v", tree.Rows(), tree.TotalHeight())
	}
	if b, _ := tree.Block(widget); b.Hidden || b.Top != 60 || b.Line != 3 {
		t.Fatalf("widget %+v", b)
	}
	if b, _ := tree.Block(thread); b.Hidden || b.Top != 180 {
		t.Fatalf("thread on a line without rows: %+v", b)
	}
	if got := tree.Line(4); got != (LineInfo{Rows: 0, RowHeight: 20}) {
		t.Fatalf("Line(4) = %+v", got)
	}
	if tree.LineTop(4) != 180 || tree.LineHeight(4) != 0 || tree.RowOf(4, 0) != 3 || tree.LineTop(7) != 220 {
		t.Fatal("geometry of lines without rows")
	}
	if p := tree.At(100); p != (Pos{Line: 3, Dy: 40, Block: widget}) {
		t.Fatalf("At inside the widget = %+v", p)
	}
	// Losing the line above is not losing a header.
	if cut := tree.Splice(2, 1, 0); cut.Line(2).Rows != 0 || cut.Rows() != 5 {
		t.Fatal("lines without rows changed when the line above went")
	}
	// New lines between two lines without rows have none either (the
	// second review: they used to be ordinary lines, so text showed in the
	// middle of the range the widget stands in for). At either end of the
	// range they are ordinary lines.
	if in := tree.Splice(5, 0, 2); in.Line(5).Rows != 0 || in.Line(6).Rows != 0 || in.Line(7).Rows != 0 || in.TotalHeight() != tree.TotalHeight() {
		t.Fatal("lines inserted among lines without rows")
	}
	if in := tree.Splice(4, 2, 3); in.Line(4).Rows != 0 || in.Line(6).Rows != 0 || in.Rows() != tree.Rows() {
		t.Fatal("lines replaced among lines without rows")
	}
	for _, at := range []int{3, 7} {
		if in := tree.Splice(at, 0, 1); in.Line(at).Rows != 1 || in.Rows() != tree.Rows()+1 {
			t.Fatalf("line inserted at %d, an end of the lines without rows", at)
		}
	}
	// A fold next to them keeps to its own lines.
	folded := tree.Fold(7, 9)
	if first, last, ok := folded.HiddenRange(8); !ok || first != 8 || last != 9 {
		t.Fatalf("HiddenRange = %d..%d", first, last)
	}
	if _, _, ok := folded.HiddenRange(5); ok {
		t.Fatal("a line without rows reported as hidden")
	}
	// Opening the widget: give the lines rows again.
	open, _ := tree.SetWraps(3, 6, 1).RemoveBlock(widget)
	if open.Rows() != 10 || open.items.Len() != 3 {
		t.Fatalf("after opening: %d rows, %d nodes", open.Rows(), open.items.Len())
	}
}
