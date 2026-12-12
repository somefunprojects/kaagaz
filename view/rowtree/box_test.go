package rowtree

import (
	"math/rand/v2"
	"testing"
)

// What a comment box asks of the tree (ruling R33): a box is a block Below
// the last line of its range, opened and closed and resized at any time.
//
//   - No line at or above the box's line moves, whatever is done to the box.
//   - Every line under it moves by exactly the box's height, and comes back
//     to exactly where it was when the box closes.
//   - A y inside the box names the box (At) and, as a row, a row of the
//     line it is under: that line is where a view scrolled into the box is
//     anchored.
//   - The box stays under its line when lines come and go above it.

// tops is the y of every line's first row.
func tops(t Tree) []float64 {
	out := make([]float64, t.Count())
	for i := range out {
		out[i] = t.LineTop(i)
	}
	return out
}

func TestBoxMovesOnlyWhatIsUnderIt(t *testing.T) {
	rng := rngSource{rand.New(rand.NewPCG(33, 1))}
	trials := 2000
	if testing.Short() {
		trials = 200
	}
	for trial := range trials {
		tree, m := randomTree(rng, 30)
		n := len(m.lines)
		if n == 0 || tree.Err() != nil {
			continue
		}
		line := rng.next(n)
		if tree.Line(line).Hidden {
			continue // a box on a folded line takes no room until the line shows
		}
		before := tops(tree)
		total := tree.TotalHeight()
		h := float64(1+rng.next(400)) / 4

		open, id := tree.AddBlock(line, Below, 1, h)
		if id == 0 {
			t.Fatalf("trial %d: the box was refused: %v", trial, open.Err())
		}
		check := func(what string, tr Tree, by float64) {
			t.Helper()
			after := tops(tr)
			for i := range before {
				want := before[i]
				if i > line {
					want += by
				}
				if after[i] != want {
					t.Fatalf("trial %d, %s: line %d (box under line %d, %v px) is at %v, want %v", trial, what, i, line, by, after[i], want)
				}
			}
			if got := tr.TotalHeight(); got != total+by {
				t.Fatalf("trial %d, %s: total %v, want %v", trial, what, got, total+by)
			}
		}
		check("opened", open, h)

		// inside the box: At names it, and the row is one of its line
		b, ok := open.Block(id)
		if !ok || b.Line != line || b.Side != Below || b.Height != h {
			t.Fatalf("trial %d: Block = %+v, %v", trial, b, ok)
		}
		for _, y := range []float64{b.Top, b.Top + h/2, b.Top + h - 1.0/64} {
			if p := open.At(y); p.Block != id || p.Line != line {
				t.Fatalf("trial %d: At(%v) = %+v, want block %d under line %d", trial, y, p, id, line)
			}
			if l, _ := open.Exact().RowAt(yUnits(y)); open.HasRow(line, 0) && l != line {
				t.Fatalf("trial %d: RowAt(%v) is on line %d, want the box's line %d", trial, y, l, line)
			}
		}
		// the box is under every row of its line
		if rows := open.Line(line).Rows; rows > 0 {
			if bot := open.RowTop(line, rows-1) + open.Line(line).RowHeight; b.Top < bot {
				t.Fatalf("trial %d: the box starts at %v, above the bottom %v of its line's rows", trial, b.Top, bot)
			}
		}

		// the comment grows (an answer arrives): only what is under moves
		h2 := h + float64(1+rng.next(200))/4
		grown, ok := open.ResizeBlock(id, h2)
		if !ok {
			t.Fatalf("trial %d: resize refused: %v", trial, grown.Err())
		}
		check("grown", grown, h2)

		closed, ok := grown.RemoveBlock(id)
		if !ok {
			t.Fatalf("trial %d: the box could not be closed", trial)
		}
		check("closed", closed, 0)
	}
}

// Several boxes under one line stack in the order they are given, and each
// can be closed without the others moving up past the line.
func TestBoxesUnderOneLineStack(t *testing.T) {
	tree := New(10, 20)
	tree, a := tree.AddBlock(4, Below, 1, 30)
	tree, c := tree.AddBlock(4, Below, 3, 50)
	tree, b := tree.AddBlock(4, Below, 2, 40) // added last, ordered between
	lineBot := tree.LineTop(4) + 20
	want := map[BlockID]float64{a: lineBot, b: lineBot + 30, c: lineBot + 70}
	for id, top := range want {
		if blk, ok := tree.Block(id); !ok || blk.Top != top {
			t.Fatalf("block %d at %v, want %v", id, blk.Top, top)
		}
	}
	if got := tree.LineTop(5); got != lineBot+120 {
		t.Fatalf("the line under the boxes is at %v, want %v", got, lineBot+120)
	}
	tree, _ = tree.RemoveBlock(b)
	if blk, _ := tree.Block(c); blk.Top != lineBot+30 {
		t.Fatalf("after closing the middle box the last is at %v, want %v", blk.Top, lineBot+30)
	}
	if got := tree.LineTop(4); got != 80 {
		t.Fatalf("the boxes' line moved to %v", got)
	}
}

// A box follows its line: lines added and removed above it move it with
// the line, and its distance from the line's top stays.
func TestBoxFollowsItsLine(t *testing.T) {
	tree := New(20, 20)
	tree, id := tree.AddBlock(10, Below, 1, 45)
	tree = tree.Splice(3, 0, 5) // five new lines above
	b, ok := tree.Block(id)
	if !ok || b.Line != 15 || b.Top != tree.LineTop(15)+20 {
		t.Fatalf("after lines were added above: %+v", b)
	}
	tree = tree.Splice(0, 8, 0)
	b, _ = tree.Block(id)
	if b.Line != 7 || b.Top != tree.LineTop(7)+20 {
		t.Fatalf("after lines were removed above: %+v", b)
	}
	// the line itself wraps to three rows: the box is under the last
	tree = tree.SetWrap(7, 3)
	b, _ = tree.Block(id)
	if b.Top != tree.RowTop(7, 2)+20 {
		t.Fatalf("under a wrapped line the box is at %v, want %v", b.Top, tree.RowTop(7, 2)+20)
	}
	if got := tree.LineTop(8); got != b.Top+45 {
		t.Fatalf("the next line is at %v, want %v", got, b.Top+45)
	}
}
