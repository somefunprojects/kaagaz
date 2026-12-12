package buffer

import (
	"iter"
	"slices"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/internal/grapheme"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// prepared is a transaction on its way to the head: cs applies to the
// text of at, and the coalesced replacements found so far are kept for the
// result (conflicts too, once found: the transaction is then refused).
// base and orig are where it started; guard lists the places (in at's
// coordinates) besides cs whose neighbourhood decided the outcome (see
// rebaseOnto).
type prepared struct {
	base      *Snapshot
	orig      change.Set
	stated    []change.Replace // the replacements as submitted, before refine; nil: orig's
	at        *Snapshot
	cs        change.Set
	conflicts []Conflict
	coalesced []Hunk
	guard     []span
}

// span is a closed range of text.
type span struct{ lo, hi int }

// rebaseOnto carries p to the head snapshot to (a later revision with the
// log since p.at). It reports refused if there is a conflict; p then
// holds the conflicts.
//
// The outcome is always that of rebasing the original transaction in one
// shot against everything since its base (oneShot), however many calls it
// takes to reach the head (Apply calls again when the head moves while it
// works without the lock). A later call only maps p over the entries since
// the previous one (the tail) when that cannot change the outcome: when no
// replacement of the tail touches, in at's coordinates, a replacement of
// p.cs or a guard (where a coalesced deletion was, and
// the text of every change since the base that meets the transaction).
// Then every replacement of the composition that meets the transaction is
// the same as before, so conflicts, coalescing, refinement and placement
// are too, and the rest only shifts. Otherwise it rebases in one shot from
// the base again. (Rebasing stage by stage instead missed conflicts: an
// insertion at the join of two deletions made in different stages touched
// each and conflicted with neither. TestStagedRebaseEqualsOneShot checks
// the equivalence on random logs and splits.)
func (p *prepared) rebaseOnto(to *Snapshot) (refused bool) {
	if tail, ok := p.carryable(to); ok {
		p.carry(tail, to)
		return false
	}
	return p.oneShot(to)
}

// carryable returns the tail from p.at to to, and whether p can be carried
// over it without changing the outcome.
func (p *prepared) carryable(to *Snapshot) (change.Set, bool) {
	if p.base == nil {
		p.base, p.orig = p.at, p.cs
	}
	if p.at == p.base || to.rev < p.at.rev {
		return change.Set{}, false
	}
	tail := composeEntries(to.log, p.at.rev, to.rev, p.at.text.Len())
	return tail, !p.touchedBy(tail)
}

// carry maps p over tail, which carryable allowed, to reach to.
func (p *prepared) carry(tail change.Set, to *Snapshot) {
	for i, g := range p.guard {
		p.guard[i].lo, p.guard[i].hi, _ = tail.MapRange(g.lo, g.hi, rope.Left, rope.Right)
	}
	p.at, p.cs = to, p.cs.Map(tail, false)
}

// touchedBy reports whether a replacement of tail meets (closed ranges) a
// replacement of p.cs widened to the word around it (wordConflicts: an
// edit in the same word conflicts without touching) or a guard.
func (p *prepared) touchedBy(tail change.Set) bool {
	regions := make([]span, 0, len(p.guard))
	regions = append(regions, p.guard...)
	for _, e := range p.cs.Edits() {
		lo, hi := wordAround(p.at.text, e.Start, e.End)
		regions = append(regions, span{lo, hi})
	}
	for _, r := range tail.Edits() {
		for _, g := range regions {
			if r.Start <= g.hi && r.End >= g.lo {
				return true
			}
		}
	}
	return false
}

// oneShot rebases the original transaction from p.base to to, by the rules
// of design §4.9 (refined after review):
//
//   - L is everything that happened since the base: the log entries
//     composed, then refined and trimmed against the base text (refine), so
//     text changed and changed back does not count and a multi-line rewrite
//     only counts its changed lines.
//   - A replacement conflicts with L if they delete a common byte or one
//     inserts strictly inside what the other deletes
//     (change.Set.Overlaps). Touching is not a conflict: change.Map places
//     touching texts by where they sit (the truth table in
//     text/change/DECISIONS.md, item 7).
//   - A replacement that deletes text and is identical to one of L (same
//     bytes deleted, same text inserted) was already made: it is dropped
//     and reported in Result.Coalesced. Pure insertions are never
//     coalesced: two agents appending the same line both get their line.
//   - What remains is mapped over L with L's insertions first where two
//     insertions meet at one point (cs.Map(L, false)): the stale actor's
//     text goes after the text typed since.
func (p *prepared) oneShot(to *Snapshot) (refused bool) {
	from := p.base
	raw := composeEntries(to.log, from.rev, to.rev, from.text.Len())
	l := refine(raw, from.text)
	p.conflicts, p.coalesced, p.guard = nil, nil, nil
	edits, ledits := p.orig.Edits(), l.Edits()

	drop := make([]bool, len(edits))
	for i, j := 0, 0; i < len(edits) && j < len(ledits); {
		switch e, f := edits[i], ledits[j]; {
		case e == f:
			if e.End > e.Start {
				drop[i] = true
				p.coalesced = append(p.coalesced, Hunk{from.rev, e})
				pos, _ := l.MapPos(e.Start, rope.Left, change.Simple)
				p.guard = append(p.guard, span{pos, pos + len(e.Text)})
			}
			i, j = i+1, j+1
		case e.Start < f.Start || e.Start == f.Start && e.End < f.End:
			i++
		default:
			j++
		}
	}
	p.guard = append(p.guard, images(raw, edits)...)

	// Group each conflicting replacement with the replacements of L it meets.
	against := map[int][]int{}
	var bad []int
	for _, o := range p.orig.Overlaps(l) {
		if drop[o.Edit] {
			continue
		}
		if _, seen := against[o.Edit]; !seen {
			bad = append(bad, o.Edit)
		}
		against[o.Edit] = append(against[o.Edit], o.Other)
	}
	for _, o := range wordConflicts(edits, p.stated, ledits, from.text) {
		if drop[o.Edit] || against[o.Edit] != nil {
			continue
		}
		bad = append(bad, o.Edit)
		against[o.Edit] = []int{o.Other}
	}
	slices.Sort(bad)
	if len(bad) > 0 {
		p.conflicts = make([]Conflict, len(bad))
		regions := make([]span, len(bad))
		for k, i := range bad {
			p.conflicts[k], regions[k] = conflictAt(to, from.rev, edits[i], ledits, against[i])
		}
		attribute(p.conflicts, regions, to.Entries(from.rev))
		p.at, p.cs = to, change.Set{}
		return true
	}

	cs := p.orig
	if slices.Contains(drop, true) {
		kept := make([]change.Replace, 0, len(edits))
		for i, e := range edits {
			if !drop[i] {
				kept = append(kept, e)
			}
		}
		cs, _ = change.New(cs.LenBefore(), kept...) // a subset of a canonical set
	}
	p.at, p.cs = to, cs.Map(l, false)
	return false
}

// wordConflicts returns the pairs (hunk of edits, replacement of L) that
// conflict although they do not overlap: the hunk was trimmed from a
// larger stated replacement, the replacement of L lies within that stated
// range or touches it (from its edge, or running past it), and the two lie
// inside one word or one grapheme cluster of the base text: every seam
// from the one to the other, the text between them included, is inside a
// word. Trimming may shrink what an edit rewrites, but not what a person
// would call the piece of text it rewrote (the front's promise, "two
// edits inside one word conflict"): an agent that restates "abc" as "ade"
// (trimmed to "bc" -> "de") must not merge with a human's X typed between
// "a" and "b" into "aXde", nor "foobar" restated as "fooBAZ" with the
// human's "fo" -> "q" into "qoBAZ", a word neither wrote. A replacement of
// L whose seam with the hunk crosses a word's edge (another word of a
// large stated range, a whole function restated to change one line) does
// not conflict by this rule; neither does a hunk that was not trimmed
// (touching is not a conflict, the truth table of text/change). Pairs
// come sorted by hunk.
func wordConflicts(edits, stated, ledits []change.Replace, base rope.Rope) []change.Overlap {
	if len(stated) == 0 {
		return nil
	}
	var out []change.Overlap
	k := 0
	for i, e := range edits {
		for k < len(stated) && stated[k].End < e.Start {
			k++
		}
		if k == len(stated) {
			break
		}
		st := stated[k]
		if st.Start == e.Start && st.End == e.End {
			continue // not trimmed: touching is at the stated edge
		}
		for j, f := range ledits {
			if f.Start > st.End {
				break
			}
			if f.End < st.Start || overlapsOne(e, f) {
				continue // outside the stated range; or an overlap, decided by Overlaps
			}
			lo, hi := f.End, e.Start // f before e
			if f.End > e.Start {
				lo, hi = e.End, f.Start // f after e (they do not overlap)
			}
			if oneWord(base, lo, hi) {
				out = append(out, change.Overlap{Edit: i, Other: j})
				break
			}
		}
	}
	return out
}

// wordAround widens [lo, hi] to the seams joined to it inside one word:
// the smallest lo and largest hi from which oneWord reaches the range.
func wordAround(text rope.Rope, lo, hi int) (int, int) {
	for lo > 0 {
		left := textOf(text, max(0, lo-utf8.UTFMax), lo)
		if !grapheme.SameWord(left, textOf(text, lo, min(text.Len(), lo+utf8.UTFMax))) {
			break
		}
		_, n := utf8.DecodeLastRuneInString(left)
		lo -= max(1, n)
	}
	for hi < text.Len() {
		right := textOf(text, hi, min(text.Len(), hi+utf8.UTFMax))
		if !grapheme.SameWord(textOf(text, max(0, hi-utf8.UTFMax), hi), right) {
			break
		}
		_, n := utf8.DecodeRuneInString(right)
		hi += max(1, n)
	}
	return lo, hi
}

// oneWord reports whether every seam from lo to hi (rune boundaries of
// base, both ends included) is inside one word or one grapheme cluster:
// lo and hi lie in one word, whatever is between is part of it.
func oneWord(base rope.Rope, lo, hi int) bool {
	for p := lo; ; {
		right := textOf(base, p, min(base.Len(), p+utf8.UTFMax))
		if !grapheme.SameWord(textOf(base, max(0, p-utf8.UTFMax), p), right) {
			return false
		}
		if p >= hi {
			return true
		}
		_, n := utf8.DecodeRuneInString(right)
		p += max(1, n)
	}
}

// overlapsOne is change.Set.Overlaps's rule for one pair.
func overlapsOne(e, f change.Replace) bool {
	switch {
	case e.Start == e.End:
		return f.Start < e.Start && e.Start < f.End
	case f.Start == f.End:
		return e.Start < f.Start && f.Start < e.End
	}
	return e.Start < f.End && f.Start < e.End
}

// images returns, in the coordinates after raw, the text of each
// replacement of raw that meets (closed ranges) a replacement of edits.
func images(raw change.Set, edits []change.Replace) []span {
	var out []span
	delta, j := 0, 0
	for _, r := range raw.Edits() {
		for j < len(edits) && edits[j].End < r.Start {
			j++
		}
		if j < len(edits) && edits[j].Start <= r.End {
			out = append(out, span{r.Start + delta, r.Start + delta + len(r.Text)})
		}
		delta += len(r.Text) - (r.End - r.Start)
	}
	return out
}

// conflictAt describes the conflict of e (a replacement in base
// coordinates) with ledits[js...]: the union of e and every replacement of
// L it meets or touches (or shares a word with, wordConflicts), located in
// cur's text; and that union in base coordinates, for attribute.
func conflictAt(cur *Snapshot, base Rev, e change.Replace, ledits []change.Replace, js []int) (Conflict, span) {
	lo, hi := min(e.Start, ledits[js[0]].Start), max(e.End, ledits[js[len(js)-1]].End)
	first, last := js[0], js[len(js)-1]
	for first > 0 && ledits[first-1].End >= lo {
		first--
		lo = min(lo, ledits[first].Start)
	}
	for last+1 < len(ledits) && ledits[last+1].Start <= hi {
		last++
		hi = max(hi, ledits[last].End)
	}
	delta := 0
	for _, f := range ledits[:first] {
		delta += len(f.Text) - (f.End - f.Start)
	}
	start := lo + delta
	for _, f := range ledits[first : last+1] {
		delta += len(f.Text) - (f.End - f.Start)
	}
	end := hi + delta
	return Conflict{
		Hunk: Hunk{base, e}, Head: cur.rev,
		Start: start, End: end, Current: textOf(cur.text, start, end),
	}, span{lo, hi}
}

// attribute fills in who touched each conflict's region: it follows the
// region (regions[k], in base coordinates: the hunk and what of L it
// conflicts with), growing, through each entry, and records the actors
// whose replacements meet it. O(E) per conflict; only paid when there are
// conflicts.
func attribute(conflicts []Conflict, regions []span, since iter.Seq[Entry]) {
	los := make([]int, len(conflicts))
	his := make([]int, len(conflicts))
	for k := range conflicts {
		los[k], his[k] = regions[k].lo, regions[k].hi
	}
	for en := range since {
		for k := range conflicts {
			c := &conflicts[k]
			if touches(en.Changes, los[k], his[k]) && !slices.Contains(c.By, en.Actor) {
				c.By = append(c.By, en.Actor)
			}
			los[k], his[k], _ = en.Changes.MapRange(los[k], his[k], rope.Left, rope.Right)
		}
	}
	for k := range conflicts {
		slices.Sort(conflicts[k].By)
	}
}

// touches reports whether a replacement of cs meets the closed range
// [lo, hi].
func touches(cs change.Set, lo, hi int) bool {
	for _, r := range cs.Edits() {
		if r.Start > hi {
			return false
		}
		if r.End >= lo {
			return true
		}
	}
	return false
}
