package rowtree

import (
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
)

func r1randomTree(rng *rand.Rand, steps int) (Tree, *r1model) {
	tree := New(25, 16)
	m := &r1model{def: 16, ls: make([]r1line, 25)}
	for i := range m.ls {
		m.ls[i].rows = 1
	}
	for i := 0; i < steps; i++ {
		r1step(rng, &tree, m)
	}
	return tree, m
}

// r1below describes everything from line on, relative to y0.
func r1below(t Tree, line int, y0 float64) string {
	s := ""
	for i := line; i < t.Count(); i++ {
		s += fmt.Sprintf("L%+v@%v ", t.Line(i), t.LineTop(i)-y0)
		for b := range t.BlocksOn(i, i) {
			if i == line && b.Side == Above {
				continue
			}
			s += fmt.Sprintf("B%d/%v/%v/%v@%v ", b.ID, b.Side, b.Height, b.Hidden, b.Top-y0)
		}
	}
	return s + fmt.Sprintf("end@%v", t.TotalHeight()-y0)
}

// r1above describes everything above line.
func r1above(t Tree, line int) string {
	s := ""
	for i := 0; i <= line; i++ {
		for b := range t.BlocksOn(i, i) {
			if i == line && b.Side == Below {
				continue
			}
			s += fmt.Sprintf("B%d/%v/%v/%v@%v ", b.ID, b.Side, b.Height, b.Hidden, b.Top)
		}
		s += fmt.Sprintf("L%+v@%v ", t.Line(i), t.LineTop(i))
	}
	return s
}

func r1blocksWhere(t Tree, keep func(Block) bool) []BlockID {
	var ids []BlockID
	for b := range t.BlocksOn(0, t.Count()-1) {
		if keep(b) {
			ids = append(ids, b.ID)
		}
	}
	return ids
}

// DECISIONS 18, first half: an operation confined to lines above a row Pos
// leaves the same content at Y(pos) and at every distance below it.
func TestReview1PosAbove(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 7))
	for iter := 0; iter < 6000; iter++ {
		tree, _ := r1randomTree(rng, 60)
		if tree.TotalHeight() == 0 || tree.Count() < 3 {
			continue
		}
		p := tree.At(math.Floor(rng.Float64()*tree.TotalHeight()*4) / 4) // exact, so == is fair
		if p.Block != 0 || p.Line == 0 {
			continue
		}
		L := p.Line
		before := r1below(tree, L, tree.Y(p))
		q := p
		after := tree
		var desc string
		mine := r1blocksWhere(tree, func(b Block) bool { return b.Line < L || b.Line == L && b.Side == Above })
		switch k := rng.IntN(10); k {
		case 0, 1, 2:
			at := rng.IntN(L + 1)
			del := rng.IntN(L - at + 1)
			ins := rng.IntN(3)
			after, q = tree.Splice(at, del, ins), p.Splice(at, del, ins)
			desc = fmt.Sprintf("Splice(%d,%d,%d)", at, del, ins)
		case 3:
			after = tree.SetWrap(rng.IntN(L), 1+rng.IntN(4))
			desc = "SetWrap"
		case 4:
			after = tree.SetRowHeight(rng.IntN(L), r1rowH[rng.IntN(len(r1rowH))])
			desc = "SetRowHeight"
		case 5:
			a := rng.IntN(L)
			b := a + rng.IntN(L-a)
			if rng.IntN(2) == 0 {
				after = tree.Fold(a, b)
			} else {
				after = tree.Unfold(a, b)
			}
			desc = fmt.Sprintf("Fold/Unfold(%d,%d)", a, b)
		case 6:
			after = tree.Unhide(rng.IntN(L))
			desc = "Unhide"
		case 7:
			line, side := rng.IntN(L+1), Side(rng.IntN(2))
			if line == L {
				side = Above
			}
			after, _ = tree.AddBlock(line, side, rng.IntN(5)-2, 12)
			desc = fmt.Sprintf("AddBlock(%d,%v)", line, side)
		case 8:
			if len(mine) == 0 {
				continue
			}
			id := mine[rng.IntN(len(mine))]
			if rng.IntN(2) == 0 {
				after, _ = tree.RemoveBlock(id)
				desc = "RemoveBlock"
			} else {
				after, _ = tree.ResizeBlock(id, 40.125)
				desc = "ResizeBlock"
			}
		case 9:
			if len(mine) == 0 {
				continue
			}
			line, side := rng.IntN(L+1), Side(rng.IntN(2))
			if line == L {
				side = Above
			}
			after, _ = tree.MoveBlock(mine[rng.IntN(len(mine))], line, side)
			desc = fmt.Sprintf("MoveBlock(->%d,%v)", line, side)
		}
		if got := r1below(after, q.Line, after.Y(q)); got != before {
			t.Fatalf("iter %d: %s above %+v (now %+v) changed what is below:\nwas %s\nnow %s\nitems %+v\n   -> %+v", iter, desc, p, q, before, got, tree.all(), after.all())
		}
	}
}

// DECISIONS 18, second half: an operation on lines below a row Pos leaves
// Y(pos), and everything above it, unchanged.
func TestReview1PosBelow(t *testing.T) {
	rng := rand.New(rand.NewPCG(8, 8))
	for iter := 0; iter < 6000; iter++ {
		tree, _ := r1randomTree(rng, 60)
		n := tree.Count()
		if tree.TotalHeight() == 0 || n < 3 {
			continue
		}
		p := tree.At(math.Floor(rng.Float64()*tree.TotalHeight()*4) / 4) // exact, so == is fair
		if p.Block != 0 || p.Line >= n-1 {
			continue
		}
		L := p.Line
		before, y0 := r1above(tree, L), tree.Y(p)
		after := tree
		var desc string
		mine := r1blocksWhere(tree, func(b Block) bool { return b.Line > L || b.Line == L && b.Side == Below })
		lineBelow := func() int { return L + 1 + rng.IntN(n-L-1) }
		switch k := rng.IntN(10); k {
		case 0, 1, 2:
			at := L + 1 + rng.IntN(n-L)
			del := rng.IntN(n - at + 1)
			ins := rng.IntN(3)
			after = tree.Splice(at, del, ins)
			if q := p.Splice(at, del, ins); q != p {
				t.Fatalf("Pos.Splice(%d,%d,%d) moved %+v to %+v", at, del, ins, p, q)
			}
			desc = fmt.Sprintf("Splice(%d,%d,%d)", at, del, ins)
		case 3:
			after = tree.SetWrap(lineBelow(), 1+rng.IntN(4))
			desc = "SetWrap"
		case 4:
			after = tree.SetRowHeight(lineBelow(), r1rowH[rng.IntN(len(r1rowH))])
			desc = "SetRowHeight"
		case 5:
			a := L + rng.IntN(n-L) // the header may be the anchor line itself
			b := a + rng.IntN(n-a)
			if rng.IntN(2) == 0 {
				after = tree.Fold(a, b)
			} else {
				after = tree.Unfold(a, b)
			}
			desc = fmt.Sprintf("Fold/Unfold(%d,%d)", a, b)
		case 6:
			after = tree.Unhide(lineBelow())
			desc = "Unhide"
		case 7:
			line, side := L+rng.IntN(n-L), Side(rng.IntN(2))
			if line == L {
				side = Below
			}
			after, _ = tree.AddBlock(line, side, rng.IntN(5)-2, 12)
			desc = fmt.Sprintf("AddBlock(%d,%v)", line, side)
		case 8:
			if len(mine) == 0 {
				continue
			}
			id := mine[rng.IntN(len(mine))]
			if rng.IntN(2) == 0 {
				after, _ = tree.RemoveBlock(id)
				desc = "RemoveBlock"
			} else {
				after, _ = tree.ResizeBlock(id, 40.125)
				desc = "ResizeBlock"
			}
		case 9:
			if len(mine) == 0 {
				continue
			}
			line, side := L+rng.IntN(n-L), Side(rng.IntN(2))
			if line == L {
				side = Below
			}
			after, _ = tree.MoveBlock(mine[rng.IntN(len(mine))], line, side)
			desc = fmt.Sprintf("MoveBlock(->%d,%v)", line, side)
		}
		if got := after.Y(p); got != y0 {
			t.Fatalf("iter %d: %s below %+v moved Y from %v to %v\nitems %+v\n   -> %+v", iter, desc, p, y0, got, tree.all(), after.all())
		}
		if got := r1above(after, L); got != before {
			t.Fatalf("iter %d: %s below %+v changed what is above:\nwas %s\nnow %s", iter, desc, p, before, got)
		}
	}
}

// A Pos inside a block: the block survives any splice, so Y(pos) must stay
// inside the block (top + Dy), whatever happens to its line.
func TestReview1PosInBlock(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 9))
	for iter := 0; iter < 4000; iter++ {
		tree, _ := r1randomTree(rng, 60)
		n := tree.Count()
		ids := r1blocksWhere(tree, func(b Block) bool { return !b.Hidden && b.Height > 0 })
		if len(ids) == 0 || n == 0 {
			continue
		}
		b, _ := tree.Block(ids[rng.IntN(len(ids))])
		p := tree.At(b.Top + b.Height/2)
		if p.Block != b.ID || p.Line != b.Line {
			t.Fatalf("At(mid of block %+v) = %+v", b, p)
		}
		at := rng.IntN(n + 1)
		del := rng.IntN(n - at + 1)
		ins := rng.IntN(3)
		after, q := tree.Splice(at, del, ins), p.Splice(at, del, ins)
		nb, ok := after.Block(b.ID)
		if !ok {
			t.Fatalf("block %d vanished in Splice(%d,%d,%d)", b.ID, at, del, ins)
		}
		if got := after.Y(q); got != nb.Top+p.Dy {
			t.Fatalf("Y = %v, block top %v + %v", got, nb.Top, p.Dy)
		}
		// q.Line is documented as the line "when the Pos was made", carried
		// through the splice. Compare with where the block really is.
		if after.Count() > 0 && q.Line != nb.Line {
			// Not promised; counted only.
			r1posLineDrift++
		}
		// The block removed: Y falls back to the row top of q.Line, which
		// must be a valid y.
		gone, _ := after.RemoveBlock(b.ID)
		if y := gone.Y(q); y < 0 || y > gone.TotalHeight() {
			t.Fatalf("Y after block removal = %v of %v", y, gone.TotalHeight())
		}
	}
	t.Logf("block Pos whose Line (after Pos.Splice) differs from Block(id).Line: %d", r1posLineDrift)
}

var r1posLineDrift int

// Anchor line deleted, or hidden.
func TestReview1PosAnchorLost(t *testing.T) {
	tree := New(10, 10).SetWrap(4, 3)
	p := tree.At(tree.RowTop(4, 2) + 3)
	if p != (Pos{Line: 4, Row: 2, Dy: 3}) {
		t.Fatalf("At = %+v", p)
	}
	// Deleted: becomes the top of line at.
	after, q := tree.Splice(3, 3, 0), p.Splice(3, 3, 0)
	if q != (Pos{Line: 3}) || after.Y(q) != 30 {
		t.Errorf("deleted anchor: %+v at %v", q, after.Y(q))
	}
	// Deleted with everything after it: clamps to the bottom.
	after, q = tree.Splice(2, 8, 0), p.Splice(2, 8, 0)
	if after.Y(q) != after.TotalHeight() {
		t.Errorf("deleted tail: Y = %v, total %v", after.Y(q), after.TotalHeight())
	}
	// Hidden: Y is where the line would reappear. The docs say a hidden
	// line "reports the y where it would reappear"; Dy is still added,
	// which puts Y inside the next visible line.
	folded := tree.Fold(2, 6)
	if got, want := folded.Y(p), folded.LineTop(4); got != want {
		t.Logf("NOTE (hazard): Y of a Pos on a hidden line = %v; hidden line top is %v (Dy %v still added)", got, want, p.Dy)
	}
	// Row clamps when the wrap count shrinks.
	shr := tree.SetWrap(4, 1)
	if got := shr.Y(p); got != shr.LineTop(4)+3 {
		t.Errorf("row clamp: %v", got)
	}
}
