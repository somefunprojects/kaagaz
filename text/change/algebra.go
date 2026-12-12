package change

import (
	"fmt"
	"strings"

	"github.com/somefunprojects/kaagaz/text/rope"
)

// Compose returns the set with the effect of s followed by next, which
// must apply to the result of s. Cost: O(len(s) + len(next) + text).
//
// The algorithm sweeps the intermediate text. There, each replacement of s
// occupies the closed span of its inserted text, and each replacement of
// next its closed range. Spans and ranges that overlap or touch form a
// group; each group becomes one replacement of the result, whose range is
// the group pulled back to the original text and whose text is the
// group's intermediate text with next's replacements applied. Groups are
// separated by unchanged bytes, so the result is canonical.
func (s Set) Compose(next Set) Set {
	if s.lenAfter != next.lenBefore {
		panic(fmt.Sprintf("change: composing a set producing %d bytes with one for %d", s.lenAfter, next.lenBefore))
	}
	a, b := s.edits, next.edits
	switch {
	case len(b) == 0:
		return s
	case len(a) == 0:
		return Set{lenBefore: s.lenBefore, lenAfter: next.lenAfter, edits: b}
	}
	out := builder{edits: make([]Replace, 0, len(a)+len(b))}
	i, j := 0, 0
	delta := 0 // net growth from a[:i]; maps unchanged offsets: intermediate = original + delta
	for i < len(a) || j < len(b) {
		g0 := 0
		switch {
		case j == len(b):
			g0 = a[i].Start + delta
		case i == len(a):
			g0 = b[j].Start
		default:
			g0 = min(a[i].Start+delta, b[j].Start)
		}
		gi, gj, deltaBefore := i, j, delta
		g1 := g0
		for {
			if i < len(a) && a[i].Start+delta <= g1 {
				g1 = max(g1, a[i].Start+delta+len(a[i].Text))
				delta += len(a[i].Text) - (a[i].End - a[i].Start)
				i++
			} else if j < len(b) && b[j].Start <= g1 {
				g1 = max(g1, b[j].End)
				j++
			} else {
				break
			}
		}
		// Groups of one replacement need no text assembly.
		switch {
		case gj == j && i-gi == 1:
			out.add(a[gi])
			continue
		case gi == i && j-gj == 1:
			out.add(Replace{b[gj].Start - delta, b[gj].End - delta, b[gj].Text})
			continue
		}

		// The group's text: s's inserted text in [g0, g1) of the
		// intermediate text, with next's replacements applied. Every byte of
		// [g0, g1) lies in one of s's spans or in one of next's ranges (the
		// group is connected), so the bytes next keeps all come from s.
		var text strings.Builder
		k, kd := gi, deltaBefore // next span of s to copy from, and its delta
		copyA := func(p, q int) {
			for ; k < i; k++ {
				start, t := a[k].Start+kd, a[k].Text
				if start >= q {
					return
				}
				if lo, hi := max(p, start), min(q, start+len(t)); lo < hi {
					text.WriteString(t[lo-start : hi-start])
				}
				if start+len(t) > q {
					return // the span continues past q
				}
				kd += len(t) - (a[k].End - a[k].Start)
			}
		}
		x := g0
		for _, e := range b[gj:j] {
			copyA(x, e.Start)
			text.WriteString(e.Text)
			x = e.End
		}
		copyA(x, g1)
		out.add(Replace{g0 - deltaBefore, g1 - delta, text.String()})
	}
	return out.set(s.lenBefore)
}

// Map transforms s, a change to the same text as other, into a change to
// the text other produces, such that applying other then s.Map(other,
// before) gives the same text as applying s then other.Map(s, !before).
// Both changes keep their insertions; text deleted by both is deleted
// once. Where the inserted texts of the two meet, they are ordered by the
// ranges they replace: by start, then by end, and only for identical
// ranges by before (s's text first if before is true). So text inserted at
// the start of a range the other side replaced goes before the other
// side's text, text inserted at its end goes after it, and only two
// insertions at one point (or two replacements of one range) depend on
// before. This is one-sided operational transformation: the caller must
// transform against a single agreed order of changes. Cost:
// O(len(s) + len(other) + text).
//
// The sweep groups replacements of both sets whose closed ranges overlap or
// touch. A group without other's replacements is shifted. In a mixed group
// every original byte is deleted by one side or both, and in other's
// result the group reads: original bytes deleted only by s, interleaved
// with other's inserted texts. The mapped change replaces each gap between
// those texts with the texts of s that the order puts there.
func (s Set) Map(other Set, before bool) Set {
	if s.lenBefore != other.lenBefore {
		panic(fmt.Sprintf("change: mapping a set for %d bytes over one for %d", s.lenBefore, other.lenBefore))
	}
	a, o := s.edits, other.edits
	if len(a) == 0 || len(o) == 0 {
		return s.shifted(other)
	}
	out := builder{edits: make([]Replace, 0, len(a)+len(o))}
	i, j := 0, 0
	delta := 0 // net growth from o[:j]
	for i < len(a) {
		if j < len(o) && o[j].End < a[i].Start {
			delta += len(o[j].Text) - (o[j].End - o[j].Start)
			j++
			continue
		}
		g0 := a[i].Start
		if j < len(o) {
			g0 = min(g0, o[j].Start)
		}
		gi, gj, deltaBefore := i, j, delta
		g1 := g0
		for {
			if i < len(a) && a[i].Start <= g1 {
				g1 = max(g1, a[i].End)
				i++
			} else if j < len(o) && o[j].Start <= g1 {
				g1 = max(g1, o[j].End)
				delta += len(o[j].Text) - (o[j].End - o[j].Start)
				j++
			} else {
				break
			}
		}
		if gj == j {
			for _, e := range a[gi:i] {
				out.add(Replace{e.Start + deltaBefore, e.End + deltaBefore, e.Text})
			}
			continue
		}

		// Walk both sides' replacements in insertion order. gap is where the
		// current gap of other's result starts; pending collects s's texts
		// that go into it.
		var pending strings.Builder
		gap := g0 + deltaBefore
		od := deltaBefore // delta before o[m]
		k, m := gi, gj
		for k < i || m < j {
			if m == j || k < i && sFirst(a[k], o[m], before) {
				pending.WriteString(a[k].Text)
				k++
				continue
			}
			u := o[m].Start + od
			out.add(Replace{gap, u, pending.String()})
			pending.Reset()
			gap = u + len(o[m].Text)
			od += len(o[m].Text) - (o[m].End - o[m].Start)
			m++
		}
		out.add(Replace{gap, g1 + delta, pending.String()})
	}
	return out.set(other.lenAfter)
}

// shifted is Map when one of the sets is empty.
func (s Set) shifted(other Set) Set {
	if len(other.edits) == 0 {
		return Set{lenBefore: other.lenAfter, lenAfter: other.lenAfter + s.lenAfter - s.lenBefore, edits: s.edits}
	}
	return Set{lenBefore: other.lenAfter, lenAfter: other.lenAfter}
}

// sFirst reports whether e's text goes before f's where they meet: the
// order of their ranges, by start then end, with before deciding between
// identical ranges.
func sFirst(e, f Replace, before bool) bool {
	switch {
	case e.Start != f.Start:
		return e.Start < f.Start
	case e.End != f.End:
		return e.End < f.End
	}
	return before
}

// MapMode selects whether MapPos reports that a position's surroundings
// were deleted.
type MapMode uint8

const (
	Simple      MapMode = iota // never reports
	TrackDel                   // reports if the bytes on both sides were deleted
	TrackBefore                // reports if the byte before was deleted
	TrackAfter                 // reports if the byte after was deleted
)

// MapPos maps pos, an offset in the text before the change, to the text
// after it. A position inside or at either end of a replacement goes
// before the inserted text with Left bias and after it with Right bias.
// ok is false if mode's condition holds; the mapped position is returned
// either way. It panics if pos is out of range. Cost: O(len(s)).
//
// Mapping through a composition agrees with mapping step by step for every
// position outside the replacements of the composition. Inside one, both
// land in its inserted text, but not always at the same end: a single
// replacement cannot remember where in its text each original position
// went (see DECISIONS.md). The tracking modes are about the bytes of the
// original text next to pos, so they too are not step-by-step quantities.
func (s Set) MapPos(pos int, b rope.Bias, mode MapMode) (mapped int, ok bool) {
	if pos < 0 || pos > s.lenBefore {
		panic(fmt.Sprintf("change: position %d out of range [0, %d]", pos, s.lenBefore))
	}
	delta := 0
	for _, e := range s.edits {
		if pos < e.Start {
			break
		}
		if pos <= e.End {
			return e.place(delta, b), e.tracks(pos, mode)
		}
		delta += len(e.Text) - (e.End - e.Start)
	}
	return pos + delta, true
}

// MapRange maps the range [start, end] (start <= end), its ends with their
// own biases, as MapPos maps positions. Mapped separately, the ends can
// cross: a range whose ends both fall in one replacement, with a start that
// does not grow left (Right) and an end that does not grow right (Left),
// maps its start after the inserted text and its end before it. That is
// the usual case of a marker exactly covering text that was replaced. Then
// MapRange returns the empty range at the earlier end, before the inserted
// text, and collapsed = true, so a marker layer can keep the marker there
// (a comment on replaced text) or drop it (a search hit), as CodeMirror's
// range sets drop such ranges. It panics on an invalid range.
func (s Set) MapRange(start, end int, startBias, endBias rope.Bias) (from, to int, collapsed bool) {
	if start > end {
		panic(fmt.Sprintf("change: MapRange of inverted range [%d, %d]", start, end))
	}
	from, _ = s.MapPos(start, startBias, Simple)
	to, _ = s.MapPos(end, endBias, Simple)
	if from > to {
		return to, to, true
	}
	return from, to, false
}

// MapSorted maps each pos[i], with bias[i] and Simple mode, in place. pos
// must be sorted; one sweep costs O(len(pos) + len(s)).
func (s Set) MapSorted(pos []int, bias []rope.Bias) {
	if len(pos) != len(bias) {
		panic("change: MapSorted with mismatched lengths")
	}
	k, delta, prev := 0, 0, 0
	for i, p := range pos {
		if p < prev || p > s.lenBefore {
			panic(fmt.Sprintf("change: MapSorted position %d unsorted or out of range [0, %d]", p, s.lenBefore))
		}
		prev = p
		for k < len(s.edits) && s.edits[k].End < p {
			delta += len(s.edits[k].Text) - (s.edits[k].End - s.edits[k].Start)
			k++
		}
		if k < len(s.edits) && s.edits[k].Start <= p {
			pos[i] = s.edits[k].place(delta, bias[i])
		} else {
			pos[i] = p + delta
		}
	}
}

// place returns where a position collapsed by e lands, given the net
// growth delta of the replacements before e.
func (e Replace) place(delta int, b rope.Bias) int {
	if b == rope.Left {
		return e.Start + delta
	}
	return e.Start + delta + len(e.Text)
}

// tracks reports whether pos, inside or at an end of e, keeps its
// surroundings under mode.
func (e Replace) tracks(pos int, mode MapMode) bool {
	switch mode {
	case TrackDel:
		return !(e.Start < pos && pos < e.End)
	case TrackBefore:
		return !(e.Start < pos)
	case TrackAfter:
		return !(pos < e.End)
	}
	return true
}

// Overlap names a conflicting pair: s.Edits()[Edit] and
// other.Edits()[Other].
type Overlap struct{ Edit, Other int }

// Overlaps returns the pairs of replacements of s and other (two changes
// to the same text) that conflict: they delete a common byte, or one
// inserts strictly inside the range the other deletes. Touching
// replacements and insertions at the same offset do not conflict. Pairs
// come in order. Cost: O(len(s) + len(other) + pairs).
func (s Set) Overlaps(other Set) []Overlap {
	if s.lenBefore != other.lenBefore {
		panic(fmt.Sprintf("change: comparing a set for %d bytes with one for %d", s.lenBefore, other.lenBefore))
	}
	var out []Overlap
	a, b := s.edits, other.edits
	for i, j := 0, 0; i < len(a) && j < len(b); {
		if conflict(a[i], b[j]) {
			out = append(out, Overlap{i, j})
		}
		// Drop whichever ends first; the other may still meet the next one.
		// Equal ends: the next replacement of either side starts past that
		// end, so neither can meet the other's current one.
		switch {
		case a[i].End < b[j].End:
			i++
		case b[j].End < a[i].End:
			j++
		default:
			i, j = i+1, j+1
		}
	}
	return out
}

func conflict(e, f Replace) bool {
	switch {
	case e.Start == e.End:
		return f.Start < e.Start && e.Start < f.End
	case f.Start == f.End:
		return e.Start < f.Start && f.Start < e.End
	}
	return e.Start < f.End && f.Start < e.End
}
