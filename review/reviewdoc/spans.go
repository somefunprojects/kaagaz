package reviewdoc

import "math"

// spans finds, among byte ranges sorted by start, those overlapping a
// query range, in time bounded by the answer, not by the ranges before it:
// an implicit interval tree over the sorted array (each middle element
// holds the largest end of its subtree). A query costs O((k+1) log n) for
// k answers, whatever the ranges are: one wide range, many nested ones,
// all identical (zz_spans_test.go). Both indexes of places use it: the
// items' (placeIndex) and the marks' (pathMarks).
type spans struct {
	start, end []int // sorted by start
	sub        []int // sub[mid]: the largest end in the subtree of mid
}

// newSpans indexes the ranges [start[i], end[i]], which must be sorted by
// start. It keeps the slices.
func newSpans(start, end []int) *spans {
	s := &spans{start: start, end: end, sub: make([]int, len(start))}
	s.build(0, len(start))
	return s
}

func (s *spans) build(lo, hi int) int {
	if lo >= hi {
		return math.MinInt
	}
	mid := int(uint(lo+hi) >> 1)
	m := max(s.end[mid], s.build(lo, mid), s.build(mid+1, hi))
	s.sub[mid] = m
	return m
}

// overlap calls yield with the index of each range overlapping [qs, qe]
// (start <= qe and end >= qs), in index order, and returns how many tree
// nodes it looked at (tests count it).
func (s *spans) overlap(qs, qe int, yield func(i int)) (examined int) {
	var walk func(lo, hi int)
	walk = func(lo, hi int) {
		if lo >= hi {
			return
		}
		mid := int(uint(lo+hi) >> 1)
		examined++
		if s.sub[mid] < qs {
			return // nothing below reaches qs
		}
		walk(lo, mid)
		if s.start[mid] > qe {
			return // this and everything after start past qe
		}
		if s.end[mid] >= qs {
			yield(mid)
		}
		walk(mid+1, hi)
	}
	walk(0, len(s.start))
	return examined
}
