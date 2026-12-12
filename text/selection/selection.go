// Package selection holds a view's selections (one or more ranges, one of
// them the main one) and moves them through other actors' edits.
//
// A view sets its selection itself after its own edits; Map is for
// everyone else's. Its bias rule, which the reference editors do not
// need because they do not distinguish actors, keeps the human's caret and
// selections from being dragged by an agent's text:
//
//   - a caret (empty range) maps with Left bias, so text inserted at the
//     caret appears after it and the next keystroke does not land inside
//     the agent's text;
//   - a non-empty range maps its start with Right bias and its end with
//     Left bias, so it never grows from someone else's insertion. If its
//     text is replaced, it collapses to a caret before the new text.
package selection

import (
	"errors"
	"fmt"
	"slices"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Range is a selection range: Anchor is the end that stays put while
// extending, Head the end that moves. Head < Anchor is a backward
// selection. Offsets are bytes.
type Range struct{ Anchor, Head int }

// From returns the lower end.
func (r Range) From() int { return min(r.Anchor, r.Head) }

// To returns the upper end.
func (r Range) To() int { return max(r.Anchor, r.Head) }

// Empty reports whether r is a caret.
func (r Range) Empty() bool { return r.Anchor == r.Head }

// Caret returns an empty range at pos.
func Caret(pos int) Range { return Range{pos, pos} }

// Set is a normalised, non-empty list of ranges: sorted by From, with no
// two overlapping. The zero value is a single caret at 0.
type Set struct {
	ranges []Range // nil means one caret at 0
	main   int
	first  int // the range the person started from before adding cursors (esc keeps it)
}

// ErrInvalid reports a selection that cannot be built.
var ErrInvalid = errors.New("selection: invalid")

// New returns the normalised set of ranges, with ranges[main] as the
// main range (or the range it was merged into).
func New(main int, ranges ...Range) (Set, error) { return NewFirst(main, main, ranges...) }

// NewFirst is New with ranges[first] as the first range (or the range it
// was merged into): the cursor the person started from before adding
// others, which esc keeps. New makes the main range the first.
func NewFirst(main, first int, ranges ...Range) (Set, error) {
	if len(ranges) == 0 || main < 0 || main >= len(ranges) || first < 0 || first >= len(ranges) {
		return Set{}, fmt.Errorf("%w: %d ranges, main %d, first %d", ErrInvalid, len(ranges), main, first)
	}
	for _, r := range ranges {
		if r.Anchor < 0 || r.Head < 0 {
			return Set{}, fmt.Errorf("%w: negative offset in %+v", ErrInvalid, r)
		}
	}
	return normalize(slices.Clone(ranges), main, first), nil
}

// Ranges returns a copy of the ranges, sorted.
func (s Set) Ranges() []Range {
	if s.ranges == nil {
		return []Range{{}}
	}
	return slices.Clone(s.ranges)
}

// Main returns the main range: the one that scrolls into view and that
// single-cursor commands use.
func (s Set) Main() Range {
	if s.ranges == nil {
		return Range{}
	}
	return s.ranges[s.main]
}

// MainIndex returns the index of the main range in Ranges.
func (s Set) MainIndex() int { return s.main }

// First returns the first range: the cursor the person started from
// before adding others.
func (s Set) First() Range {
	if s.ranges == nil {
		return Range{}
	}
	return s.ranges[s.first]
}

// FirstIndex returns the index of the first range in Ranges.
func (s Set) FirstIndex() int { return s.first }

// Map moves s through cs, an edit made by another actor, with the bias
// rule in the package comment, and normalises the result. It panics if a
// range lies outside the text cs applies to. Cost: O(len(ranges) +
// len(cs)) for a sorted set; each end is mapped once.
func (s Set) Map(cs change.Set) Set {
	ranges := s.Ranges()
	for i, r := range ranges {
		if r.Empty() {
			p, _ := cs.MapPos(r.Head, rope.Left, change.Simple)
			ranges[i] = Caret(p)
			continue
		}
		from, to, _ := cs.MapRange(r.From(), r.To(), rope.Right, rope.Left)
		if r.Head < r.Anchor {
			from, to = to, from
		}
		ranges[i] = Range{Anchor: from, Head: to}
	}
	return normalize(ranges, s.main, s.first)
}

// normalize sorts ranges and merges overlapping ones, keeping track of
// the main and first ranges. The merge rule is CodeMirror's (EditorSelection.normalized
// in @codemirror/state, MIT): a non-empty range merges with the previous
// one if it starts before the previous one ends, an empty range also if it
// sits at its end. The merged range keeps the direction of the later one.
func normalize(ranges []Range, main, first int) Set {
	idx := make([]int, len(ranges))
	for i := range idx {
		idx[i] = i
	}
	slices.SortStableFunc(idx, func(a, b int) int { return ranges[a].From() - ranges[b].From() })
	sorted := make([]Range, 0, len(ranges))
	p, f := 0, 0
	for _, i := range idx {
		r := ranges[i]
		if n := len(sorted); n > 0 {
			prev := sorted[n-1]
			if r.Empty() && r.From() <= prev.To() || r.From() < prev.To() {
				from, to := prev.From(), max(r.To(), prev.To())
				if r.Head < r.Anchor {
					sorted[n-1] = Range{Anchor: to, Head: from}
				} else {
					sorted[n-1] = Range{Anchor: from, Head: to}
				}
				if i == main {
					p = n - 1
				}
				if i == first {
					f = n - 1
				}
				continue
			}
		}
		if i == main {
			p = len(sorted)
		}
		if i == first {
			f = len(sorted)
		}
		sorted = append(sorted, r)
	}
	return Set{ranges: sorted, main: p, first: f}
}
