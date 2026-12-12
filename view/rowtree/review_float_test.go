package rowtree

import (
	"fmt"
	"math"
	"testing"
)

// r1atSane checks that At(y), for a y inside the window, names a place
// whose extent contains y to within eps. It returns a description of the
// failure, or "".
func r1atSane(tree Tree, y, eps float64) (msg string) {
	defer func() {
		if r := recover(); r != nil {
			msg = fmt.Sprintf("At(%v) panicked: %v", y, r)
		}
	}()
	p := tree.At(y)
	h := 0.0
	if p.Block != 0 {
		b, ok := tree.Block(p.Block)
		if !ok {
			return fmt.Sprintf("At(%v) = %+v: no such block", y, p)
		}
		h = b.Height
	} else {
		if p.Line < 0 || p.Line >= tree.Count() {
			return fmt.Sprintf("At(%v) = %+v: line out of range", y, p)
		}
		h = tree.Line(p.Line).RowHeight
	}
	if p.Dy < -eps || p.Dy > h+eps {
		return fmt.Sprintf("At(%v) = %+v: Dy outside the place's %v px (total %v, %d lines)", y, p, h, tree.TotalHeight(), tree.Count())
	}
	if got := tree.Y(p); math.Abs(got-y) > eps {
		return fmt.Sprintf("Y(At(%v)) = %v", y, got)
	}
	return ""
}

// Every line has its own inexact row height, so every line is its own
// tree item and the tree has several levels. A y at (or one ulp around)
// every line top must resolve to a row that contains it.
//
// DEFECT this demonstrates: At's seek predicate compares float sums, and
// float addition is not associative. A parent node can say "the answer is
// in this child" (prefix + child sum > y) while no prefix inside the child
// exceeds y. sumtree.SeekBy then parks the cursor at the end of the whole
// tree (or one past the end of a leaf), and At answers with the LAST row
// of the document and a huge negative Dy, or panics.
func TestReview1AtInexactMultiLevel(t *testing.T) {
	for _, n := range []int{300, 5000, 100000} {
		tree := New(n, 17.1)
		for i := 0; i < n; i++ {
			tree = tree.SetRowHeight(i, 16.333+float64(i%13)*0.1+float64(i%7)*0.013)
		}
		bad := 0
		for i := 0; i < n; i++ {
			top := tree.LineTop(i)
			for _, y := range []float64{math.Nextafter(top, math.Inf(-1)), top, math.Nextafter(top, math.Inf(1))} {
				if y < 0 {
					continue
				}
				if msg := r1atSane(tree, y, 1e-6); msg != "" {
					if bad < 5 {
						t.Errorf("n=%d line %d: %s", n, i, msg)
					}
					bad++
				}
			}
		}
		if bad > 0 {
			t.Errorf("n=%d: %d of %d probes wrong", n, bad, 3*n)
		}
	}
}

// The same with blocks of inexact height between plain default-height
// lines: the realistic shape (comment threads in a plain file).
func TestReview1AtInexactBlocks(t *testing.T) {
	const n = 40000
	tree := New(n, 17.1)
	var ids []BlockID
	for i := 0; i < n; i += 2 {
		var id BlockID
		tree, id = tree.AddBlock(i, Below, 0, 33.33+float64(i%11)*0.7)
		ids = append(ids, id)
	}
	bad := 0
	for _, id := range ids {
		b, _ := tree.Block(id)
		for _, y := range []float64{math.Nextafter(b.Top, math.Inf(-1)), b.Top, math.Nextafter(b.Top, math.Inf(1)), b.Top + b.Height, math.Nextafter(b.Top+b.Height, math.Inf(-1))} {
			if msg := r1atSane(tree, y, 1e-6); msg != "" {
				if bad < 5 {
					t.Errorf("block %d: %s", id, msg)
				}
				bad++
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d probes wrong", bad)
	}
}

// The smallest form of the boundary problem: a plain file, one tree item,
// row height 17.1. "Which line is at the y where line i starts" must be
// line i. At computes int((y-top)/lineH), and fl(i*17.1)/17.1 can come out
// just under i, so At answers line i-1 with Dy equal to a whole row
// height: a place that does not contain y.
func TestReview1AtLineTopPlain(t *testing.T) {
	for _, h := range []float64{17.1, 16.333, 19.3} {
		tree := New(200000, h)
		bad, first := 0, -1
		var firstPos Pos
		for i := 0; i < tree.Count(); i++ {
			if p := tree.At(tree.LineTop(i)); p.Line != i {
				if bad == 0 {
					first, firstPos = i, p
				}
				bad++
			}
		}
		if bad > 0 {
			t.Errorf("row height %v: At(LineTop(i)).Line != i for %d of %d lines; first: line %d (top %v) -> %+v", h, bad, tree.Count(), first, tree.LineTop(first), firstPos)
		}
	}
	// With an inexact block above, the subtraction y-top loses bits too
	// and about half of all lines are affected.
	tree := New(2000, 17.1)
	tree, _ = tree.AddBlock(0, Above, 0, 33.33)
	bad := 0
	for i := 0; i < tree.Count(); i++ {
		if tree.At(tree.LineTop(i)).Line != i {
			bad++
		}
	}
	if bad > 0 {
		t.Errorf("one 33.33 px block above 2000 lines of 17.1: At(LineTop(i)).Line != i for %d lines", bad)
	}
}
