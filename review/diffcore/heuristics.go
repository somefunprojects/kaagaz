package diffcore

import (
	"bytes"

	"github.com/somefunprojects/kaagaz/review/bytetext"
)

// This file holds the passes that turn an alignment into exact, readable
// line edits. Exactness comes from restoreExact; the other passes only move
// or widen edits over byte-equal lines, which keeps every diff valid, so
// they change presentation and never correctness.

// restoreExact turns each aligned pair whose raw bytes differ into an edit.
// Alignment ignores indentation, trailing whitespace and terminators, so
// this is where those changes become visible. After it, every unedited line
// of base is byte-equal to its partner in target.
func restoreExact(base, target *bytetext.Text, es []edit, bud *budget) []edit {
	var out editList
	a, b := 0, 0 // the next unedited pair
	gap := func(end int) {
		bud.tally(1 + end - a)
		for ; a < end; a, b = a+1, b+1 {
			if !bytes.Equal(base.Line(a), target.Line(b)) {
				out.add(edit{a, a + 1, b, b + 1})
			}
		}
	}
	for _, e := range es {
		gap(e.a0)
		out.add(e)
		a, b = e.a1, e.b1
	}
	gap(base.Lines())
	return out
}

// trimEdges shrinks every edit by its byte-equal leading and trailing lines
// and drops edits that become empty, so the result is canonical: no hunk
// starts or ends with an unchanged pair (see Verify). It is linear: every
// line it compares leaves an edit for good.
func trimEdges(base, target *bytetext.Text, es []edit, bud *budget) []edit {
	out := es[:0]
	for _, e := range es {
		size := e.size()
		e = trimEqualLines(base, target, e)
		bud.tally(1 + size - e.size())
		if !e.empty() {
			out = append(out, e)
		}
	}
	return out
}

// trimEqualLines shrinks e by its byte-equal leading and trailing lines.
func trimEqualLines(base, target *bytetext.Text, e edit) edit {
	for e.a0 < e.a1 && e.b0 < e.b1 && bytes.Equal(base.Line(e.a0), target.Line(e.b0)) {
		e.a0++
		e.b0++
	}
	for e.a0 < e.a1 && e.b0 < e.b1 && bytes.Equal(base.Line(e.a1-1), target.Line(e.b1-1)) {
		e.a1--
		e.b1--
	}
	return e
}

// maxSlide bounds how far slide moves one edit, to keep it linear. VS Code
// uses the same limit (shiftSequenceDiffs, maxShiftLimit).
const maxSlide = 100

// slide moves pure insertions and deletions along runs of repeated lines.
//
// Such an edit is ambiguous: deleting "b\n" from "a\nb\nb\nc\n" can be
// shown as the first or the second "b". Moving the edit down one line is
// valid when the line it uncovers at its top equals the line it covers at
// its bottom, so the diff stays correct at every position. slide first
// merges an edit into a neighbour when it can reach it (one hunk instead of
// two), then places the rest by splitPenalty.
//
// The merging pass follows VS Code's joinSequenceDiffsByShifting
// (heuristicSequenceOptimizations.ts, MIT). The placement score is our own
// reading of Michael Haggerty's indent heuristic: prefer boundaries after
// blank lines and before less indented lines.
//
// slide spends from bud and leaves the remaining edits where they are once
// it runs out.
func slide(base, target *bytetext.Text, es []edit, bud *budget) []edit {
	es = joinBySliding(es,
		func(i, j int) bool { return sameLine(base, i, j) },
		func(i, j int) bool { return sameLine(target, i, j) }, bud)
	for i, e := range es {
		if !e.pure() {
			continue
		}
		if !bud.spend(1) {
			break
		}
		t, s, end := side(base, target, e)
		// Room to move, keeping at least one line from a neighbour.
		lo, hi := 0, base.Lines()
		if i > 0 {
			lo = es[i-1].a1 + 1
		}
		if i+1 < len(es) {
			hi = es[i+1].a0 - 1
		}
		up, down := 0, 0
		for up < maxSlide && e.a0-up > lo && sameLine(t, s-up-1, end-up-1) {
			up++
		}
		for down < maxSlide && e.a1+down < hi && sameLine(t, s+down, end+down) {
			down++
		}
		best, bestPenalty := 0, 0
		for d := -up; d <= down; d++ {
			// Ties go to the bottom-most position, git's default.
			if p := splitPenalty(t, s+d) + splitPenalty(t, end+d); d == -up || p <= bestPenalty {
				best, bestPenalty = d, p
			}
		}
		bud.spend(2 * (up + down))
		es[i] = e.shift(best)
	}
	return es
}

// side returns the text and line range that pure edit e inserts or deletes.
func side(base, target *bytetext.Text, e edit) (t *bytetext.Text, start, end int) {
	if e.a0 == e.a1 {
		return target, e.b0, e.b1
	}
	return base, e.a0, e.a1
}

func sameLine(t *bytetext.Text, i, j int) bool { return bytes.Equal(t.Line(i), t.Line(j)) }

// joinBySliding merges each pure edit into its previous or next edit when it
// can slide all the way to it. eqA and eqB report whether two elements of
// the base and target sequences are equal. Each comparison costs one step of
// bud; once it runs out, no more edits are merged.
func joinBySliding(es []edit, eqA, eqB func(i, j int) bool, bud *budget) []edit {
	canSlide := func(e edit, d int) bool { // by d elements, down if d > 0
		eq, s, end := eqA, e.a0, e.a1
		if e.a0 == e.a1 {
			eq, s, end = eqB, e.b0, e.b1
		}
		for i := 1; i <= max(d, -d); i++ {
			if !bud.spend(1) {
				return false
			}
			if d > 0 && !eq(s+i-1, end+i-1) || d < 0 && !eq(s-i, end-i) {
				return false
			}
		}
		return true
	}
	var up []edit
	for _, e := range es {
		if n := len(up); n > 0 && e.pure() {
			prev := up[n-1]
			if gap := e.a0 - prev.a1; canSlide(e, -gap) {
				up[n-1] = edit{prev.a0, e.a1 - gap, prev.b0, e.b1 - gap}
				continue
			}
		}
		up = append(up, e)
	}
	var out []edit
	for i, e := range up {
		if i+1 < len(up) && e.pure() {
			next := up[i+1]
			if gap := next.a0 - e.a1; canSlide(e, gap) {
				up[i+1] = edit{e.a0 + gap, next.a1, e.b0 + gap, next.b1}
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

// splitPenalty scores a hunk boundary between lines p-1 and p of t; lower is
// better. The best boundaries sit after a blank line and before a line at
// low indentation, such as between two top-level declarations. A boundary
// between a block's opening line and its more indented body is the worst.
func splitPenalty(t *bytetext.Text, p int) int {
	if p == 0 || p == t.Lines() {
		return 0
	}
	penalty := 0
	if !bytetext.IsBlank(t.Line(p - 1)) {
		penalty += 30
	}
	if bytetext.IsBlank(t.Line(p)) {
		penalty += 10
	}
	next := nearestIndent(t, p, 1)
	if next < 0 {
		return penalty // only blank lines follow, like the end of the file
	}
	penalty += next
	if prev := nearestIndent(t, p-1, -1); prev >= 0 && next > prev {
		penalty += 20
	}
	return penalty
}

// nearestIndent returns the indentation of the first non-blank line at or
// beyond line i in direction dir (+1 or -1), looking at most 20 lines away,
// or -1 if there is none.
func nearestIndent(t *bytetext.Text, i, dir int) int {
	for n := 0; n < 20 && i >= 0 && i < t.Lines(); n, i = n+1, i+dir {
		if line := t.Line(i); !bytetext.IsBlank(line) {
			return indent(line)
		}
	}
	return -1
}

// indent returns the width of line's leading whitespace in columns, with
// tab stops every 8 columns.
func indent(line []byte) int {
	col := 0
	for _, c := range line {
		switch c {
		case ' ':
			col++
		case '\t':
			col += 8 - col%8
		default:
			return col
		}
	}
	return col
}

// mergeTrivialGaps merges two edits separated by at most two trivial lines
// (blank, or only brackets and separators) when either edit, as aligned,
// touches more than 5 lines, so a reviewer sees one change instead of two
// split by a "}". The gap lines are byte-equal, so including them in an edit
// stays correct. This is VS Code's removeVeryShortMatchingLinesBetweenDiffs
// (heuristicSequenceOptimizations.ts, MIT), restricted to trivial lines.
//
// The size rule looks at the edits as they were before any merge, in one
// pass. Judging the growing merged edit instead (as VS Code's repeated
// passes do) lets one large edit swallow a whole file of small ones across
// "}" lines, and takes quadratic time. With the rule on original edits, each
// merge absorbs at most two lines next to an edit of at least six, so the
// absorbed lines never exceed the changed lines.
func mergeTrivialGaps(t *bytetext.Text, es []edit, bud *budget) []edit {
	if len(es) < 2 {
		return es
	}
	out := []edit{es[0]}
	for i := 1; i < len(es); i++ {
		prev, e := es[i-1], es[i]
		gap := e.a0 - prev.a1
		if gap <= 2 && bud.spend(1+gap) && (prev.size() > 5 || e.size() > 5) && trivialLines(t, prev.a1, e.a0) {
			last := &out[len(out)-1]
			last.a1, last.b1 = e.a1, e.b1
			continue
		}
		out = append(out, e)
	}
	return out
}

// maxTrivialLine bounds the length of a line that mergeTrivialGaps may
// absorb, whitespace included.
const maxTrivialLine = 32

func trivialLines(t *bytetext.Text, from, to int) bool {
	for i := from; i < to; i++ {
		key := bytetext.AlignKey(t.Line(i))
		if len(t.Line(i)) > maxTrivialLine || len(key) > 3 || len(bytes.Trim(key, "{}()[];,")) > 0 {
			return false
		}
	}
	return true
}
