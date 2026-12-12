package rowtree

import (
	"math/rand/v2"
	"testing"
)

// randomTree returns a tree and model after steps random operations.
func randomTree(rng rngSource, steps int) (Tree, *model) {
	lines := 5 + rng.next(40)
	tree, m := New(lines, 16), newModel(lines, 16)
	for range steps {
		step(&tree, m, rng, len(m.lines))
	}
	return tree, m
}

// TestScrollStaysPutWhenThingsAboveChange is the reason scroll positions
// are a Pos. Take the place at a random y, apply any operation confined to
// the lines above it, and resolve the place again: the same content must
// be at the new y, and at every distance below it.
func TestScrollStaysPutWhenThingsAboveChange(t *testing.T) {
	rng := rngSource{rand.New(rand.NewPCG(11, 5))}
	moved := 0
	trials := 4000
	if testing.Short() {
		trials = 400
	}
	for trial := range trials {
		tree, m := randomTree(rng, 40)
		total := tree.TotalHeight()
		if len(m.lines) == 0 || total == 0 {
			continue
		}
		y := float64(rng.next(int(total*8))) / 8
		p := tree.At(y)

		after := tree
		o := step(&after, m, rng, p.Line)
		agree(t, after, m)
		q := p.Splice(o.at, o.del, o.ins)
		y2 := after.Y(q)
		if y2 != y {
			moved++
		}
		// Below a block the view starts in, blocks of the same line may
		// be re-sorted by a splice that moves others onto it, so only
		// the place itself is checked.
		depths := []float64{0, 3.25, 17, 100, 1000, total}
		if p.Block != 0 {
			depths = depths[:1]
		}
		for _, d := range depths {
			want := tree.At(y+d).Splice(o.at, o.del, o.ins)
			if got := after.At(y2 + d); got != want {
				t.Fatalf("trial %d: after %s above line %d, %v px below the scroll position: %+v, want %+v",
					trial, o.desc, p.Line, d, got, want)
			}
		}
	}
	if moved < trials/8 {
		t.Fatalf("only %d of the edits changed the y of the scroll position; the test is not testing much", moved)
	}
}

// TestScrollStaysPutWhenThingsBelowChange: nothing done to lines below a
// place changes its y.
func TestScrollStaysPutWhenThingsBelowChange(t *testing.T) {
	rng := rngSource{rand.New(rand.NewPCG(12, 5))}
	for trial := range 3000 {
		tree, m := randomTree(rng, 40)
		n := len(m.lines)
		if n < 3 {
			continue
		}
		line := rng.next(n - 2)
		if m.lines[line].depth > 0 || m.lines[line].rows == 0 {
			continue
		}
		p := Pos{Line: line, Row: rng.next(m.lines[line].rows), Dy: 2.5}
		y := tree.Y(p)
		below := line + 1 + rng.next(n-line-1)
		var after Tree
		switch rng.next(6) {
		case 0:
			after = tree.Splice(below, rng.next(n-below+1), rng.next(4))
		case 1:
			after = tree.SetWrap(below, 1+rng.next(5))
		case 2:
			after, _ = tree.AddBlock(below, Side(rng.next(2)), 0, 50)
		case 3:
			after = tree.Fold(below, below+rng.next(n-below))
		case 4:
			after = tree.SetRowHeight(below, 40)
		case 5:
			after = tree.Unhide(below)
		}
		if got := after.Y(p); got != y {
			t.Fatalf("trial %d: y of line %d moved from %v to %v after an edit at line %d", trial, line, y, got, below)
		}
	}
}

func TestPosSplice(t *testing.T) {
	p := Pos{Line: 10, Row: 2, Dy: 3}
	for _, c := range []struct {
		at, del, ins int
		want         Pos
	}{
		{11, 5, 5, p},                            // below: untouched
		{3, 0, 4, Pos{Line: 14, Row: 2, Dy: 3}},  // inserted above
		{10, 0, 2, Pos{Line: 12, Row: 2, Dy: 3}}, // inserted exactly at the line: pushed down
		{3, 2, 0, Pos{Line: 8, Row: 2, Dy: 3}},   // removed above
		{8, 3, 1, Pos{Line: 8}},                  // the line itself removed
		{10, 1, 0, Pos{Line: 10}},                // the line itself removed
		{0, 10, 0, Pos{Line: 0, Row: 2, Dy: 3}},  // everything above removed
		{0, 11, 7, Pos{Line: 0}},                 // removed, as the last line of the range
		{9, 1, 3, Pos{Line: 12, Row: 2, Dy: 3}},  // line above replaced
	} {
		if got := p.Splice(c.at, c.del, c.ins); got != c.want {
			t.Errorf("Splice(%d, %d, %d) = %+v, want %+v", c.at, c.del, c.ins, got, c.want)
		}
	}
	// A place inside a block keeps its offset in the block even when
	// the block's line is removed, because the block survives.
	b := Pos{Line: 10, Dy: 7, Block: 4}
	if got, want := b.Splice(8, 5, 0), (Pos{Line: 8, Dy: 7, Block: 4}); got != want {
		t.Errorf("block Pos: %+v, want %+v", got, want)
	}
}

// TestBlockPosSurvivesItsLine: the view is scrolled into a comment thread
// and the thread's line is deleted. The thread moves; the view goes with
// it.
func TestBlockPosSurvivesItsLine(t *testing.T) {
	tree := New(100, 20)
	tree, id := tree.AddBlock(50, Below, 0, 300)
	y := tree.LineTop(51) - 100
	p := tree.At(y)
	if p.Block != id || p.Dy != 200 {
		t.Fatalf("At = %+v", p)
	}
	after := tree.Splice(40, 20, 0)
	q := p.Splice(40, 20, 0)
	b, _ := after.Block(id)
	if b.Line != 39 || b.Side != Below {
		t.Fatalf("block is at %+v", b)
	}
	if got := after.At(after.Y(q)); got != (Pos{Line: 39, Dy: 200, Block: id}) {
		t.Fatalf("resolved to %+v", got)
	}
	// Once the block is removed the position falls back to its line.
	gone, _ := after.RemoveBlock(id)
	if got, want := gone.Y(q), gone.LineTop(40); got != want {
		t.Fatalf("Y without the block = %v, want %v", got, want)
	}
}

// TestAnchorByRowStart: a paragraph of three source lines is laid out as
// one flow of four rows. Rows belong to the line they start in, so the
// lines have 2, 0 and 2 rows. The view is anchored on the flow's third row,
// which starts at byte 130. Then the flow re-breaks into five rows, and
// that byte now starts the fourth row, in another line.
func TestAnchorByRowStart(t *testing.T) {
	tree := New(10, 20).SetWrap(4, 2).SetWrap(5, 0).SetWrap(6, 2)
	starts := map[[2]int]int{{4, 0}: 60, {4, 1}: 95, {6, 0}: 130, {6, 1}: 170}
	y := tree.RowTop(6, 0) + 5
	a := tree.AnchorAt(y, func(line, row int) (int, bool) {
		off, ok := starts[[2]int{line, row}]
		return off, ok
	})
	if want := (Anchor{Pos: Pos{Line: 6, Dy: 5}, RowStart: 130, HasRowStart: true}); a != want {
		t.Fatalf("anchor %+v", a)
	}
	rewrapped := tree.SetWrap(4, 1).SetWrap(5, 3).SetWrap(6, 1)
	rowOf := func(off int) (int, int, bool) { return 5, 2, off == 130 }
	if got, want := rewrapped.AnchorY(a, rowOf), rewrapped.RowTop(5, 2)+5; got != want {
		t.Fatalf("AnchorY = %v, want %v", got, want)
	}
	// Without a translation the anchor is its line and row.
	if got, want := rewrapped.AnchorY(a, nil), rewrapped.RowTop(6, 0)+5; got != want {
		t.Fatalf("AnchorY without rowOf = %v, want %v", got, want)
	}
	// In a block, the block is the anchor and bytes are not asked for.
	tree, id := tree.AddBlock(2, Below, 0, 50)
	b := tree.AnchorAt(tree.LineTop(3)-10, func(int, int) (int, bool) { panic("asked for a row start in a block") })
	if b.Block != id || b.HasRowStart || tree.AnchorY(b, rowOf) != tree.LineTop(3)-10 {
		t.Fatalf("block anchor %+v", b)
	}
}
