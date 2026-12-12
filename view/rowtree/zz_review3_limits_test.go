package rowtree

// Third independent review: what is still open after ruling R11. Every test
// in this file FAILS on the code as reviewed, for the reason in its comment.
// (A randomized slice model of my own, 160,000 edits with heights and row
// counts at the limits and 2,800 refusals, found nothing and was removed,
// as passing tests are not to be left behind.)

import (
	"errors"
	"testing"
)

// FAILS: both calls panic.
//
// Ruling R11: "Row tree refuses states it cannot answer ... an edit that
// would exceed a limit ... returns the tree unchanged with Err() set."
// MaxLines is one of the package's four named limits ("The limits",
// units.go), and it is the one a caller reaches with arguments that are each
// in range for the tree it has: a text of 2^31-1 lines that gains one. The
// view passes rope line counts straight through (view/wrap.go: resetTree
// calls New(text.LineCount(), ..), spliceTree calls Splice(at, del, ins)),
// so a buffer of 2^31 lines (2 GiB of newlines) crashes the editor in the
// layout instead of being refused.
//
// The package comment says otherwise ("The others bound arguments, and
// exceeding them panics"), and DECISIONS.md 20 lists it as a doubt: the
// ruling and the package disagree, and this test takes the ruling's side.
func TestZZReview3MaxLinesPanicsInsteadOfRefusing(t *testing.T) {
	try := func(what string, edit func() Tree) {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("%s panicked (%v); R11: an edit that would exceed a limit returns the tree unchanged with Err() set", what, r)
			}
		}()
		if u := edit(); u.Err() == nil {
			t.Errorf("%s: %d lines and no Err", what, u.Count())
		}
	}
	full := New(MaxLines, 0)
	if full.Err() != nil || full.Count() != MaxLines {
		t.Fatalf("New(MaxLines, 0): %v", full.Err())
	}
	try("Splice(0, 0, 1) on MaxLines lines", func() Tree { return full.Splice(0, 0, 1) })
	try("New(MaxLines+1, 0)", func() Tree { return New(MaxLines+1, 0) })
}

// FAILS: RowAt answers line 1, row 0, and line 1 has no rows.
//
// DECISIONS.md, "No undefined states": the earlier rounds answered with "a
// default that names something that is not there (line 0, row 0 of an empty
// window)", and the rule now is that no state has such an answer. Decision
// 23 closed it for the one case of a window without height; Exact.RowAt
// says of itself "If nothing has height it is 0, 0, which need not exist
// (HasRow)", the only exception it names. But Exact is "the text view's
// Heights interface" (package comment), whose RowAt is "the row containing
// y, clamped to the rows there are" (view/viewport.go), and it still names a
// row that is not there whenever y is in a block on a line without rows.
// That is not a corner: it is the package's own recipe for a widget ("a
// widget that stands in for a range of lines, the first included, is a block
// above the first of them with all of them set to zero rows"). Every y
// inside the widget gives a row for which HasRow is false, Rows is 0, and
// whose RowTop is below y, so a view that paints from RowAt(scrollY) starts
// at a row that does not exist. The class: Heights has no way to say
// "block", so RowAt and LineAt invent a row.
func TestZZReview3RowAtNamesMissingRowInWidget(t *testing.T) {
	tree := New(6, 16).SetWraps(1, 3, 0) // lines 1..3 are behind a widget
	tree, id := tree.AddBlock(1, Above, 0, 100)
	if tree.Err() != nil || id == 0 {
		t.Fatal(tree.Err())
	}
	x := tree.Exact()
	y := Units(50 * UnitsPerPixel) // inside the widget, which is at 16..116 px
	line, row := x.RowAt(y)
	if !tree.HasRow(line, row) {
		t.Errorf("RowAt(%d) = line %d, row %d, but that line has %d rows (HasRow false) and things have height (Total %d)", y, line, row, x.Rows(line), x.Total())
	}
	if top := x.RowTop(line, row); top > y {
		t.Errorf("RowAt(%d) = line %d, row %d, whose RowTop is %d, below y: the row does not contain y", y, line, row, top)
	}
}

// FAILS: Y(At(y)) is y - 2 px.
//
// Tree.At: "a y at or below the bottom [gives] the last place with a Dy past
// its height, so that Y(At(y)) is y whenever anything in the window has
// height", and the package comment calls the float64 methods "a second
// spelling, not a second contract", exact because of MaxTotalHeight. That
// argument covers ys inside a window; At also accepts "any y", and for a y
// of 2^48 px or more (twice the tallest window) Dy = y - top is rounded and
// top + Dy is rounded again, to a neighbour of y. Harmless at the sizes the
// view scrolls to; it is here because the sentence is written without a
// bound. The Units spelling (Exact.At) has no such case.
func TestZZReview3YOfAtFarBelowTheWindow(t *testing.T) {
	tree := New(2, 1) // the last row is at 1 px
	y := float64(1<<53 + 6)
	if got := tree.Y(tree.At(y)); got != y {
		t.Errorf("Y(At(%v)) = %v", y, got)
	}
}

// FAILS: Err reports the Splice, and the first refusal is gone.
//
// Tree.Err: "The error stays on it and on every tree made from it, so that a
// chain of edits can be checked once at its end; it is the first refusal
// that is kept." A refused Splice replaces whatever was there (refuse:
// t.err == nil || outOfStep), so a chain checked at its end no longer shows
// that an earlier edit was dropped. Both facts matter to the caller (redo
// the first edit; rebuild the tree), and Err has room for one. errors.Join,
// or a Splice error that wraps the earlier one, would keep both.
//
// The scenario is also the class R11 leaves open: height is only counted
// when it shows, so SetRowHeight and SetWraps on hidden lines are accepted
// however tall, and the refusal lands later on the edit that shows them,
// here a Splice that deletes the fold's header, which is the one edit that
// cannot be refused without losing the tree (OutOfStep).
func TestZZReview3FirstRefusalReplacedBySplice(t *testing.T) {
	tree := New(4, 16).Fold(0, 2).SetRowHeight(1, MaxHeight).SetWrap(1, 1<<20) // hidden: 2^56 units, accepted
	if tree.Err() != nil {
		t.Fatal(tree.Err())
	}
	first := tree.SetWrap(0, 0) // the header cannot lose its row
	if !errors.Is(first.Err(), ErrHeaderRows) {
		t.Fatalf("SetWrap(0, 0) on a fold header: Err = %v", first.Err())
	}
	last := first.Splice(0, 1, 0) // deleting the header shows 2^56 units
	if !errors.Is(last.Err(), ErrTooTall) {
		t.Fatalf("Splice that shows 2^56 units: Err = %v", last.Err())
	}
	if !errors.Is(last.Err(), ErrHeaderRows) {
		t.Errorf("after SetWrap (refused: %v) and Splice (refused), Err = %v: the first refusal is not kept", first.Err(), last.Err())
	}
}
