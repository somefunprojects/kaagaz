package diffcore

import (
	"bytes"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/review/bytetext"
)

// innerMaxCost bounds the Myers work for one hunk's inner edits. Beyond it
// the hunk gets no inner edits; they are display hints, so dropping them
// loses nothing but highlighting.
const innerMaxCost = 1 << 20

// innerDiffer computes word-level edits inside modified hunks. It keeps its
// scratch space between hunks.
type innerDiffer struct {
	in     bytetext.Interner
	ta, tb []int    // token start offsets, plus the end offset
	ka, kb []uint32 // token ids
	out    editList
	m      myers
}

// diff returns the edits turning old into new at token granularity, or nil
// if the budget does not allow computing them.
//
// Tokens are words (runs of letters, digits and '_'), runs of horizontal
// whitespace, line terminators, and single other characters. Diffing tokens
// rather than characters keeps edits on word boundaries, which is what VS
// Code's extendDiffsToEntireWordIfAppropriate achieves after a character
// diff.
func (d *innerDiffer) diff(old, new []byte, bud *budget) []InnerEdit {
	if bud.done {
		return nil
	}
	d.ta, d.ka = d.tokens(d.ta[:0], d.ka[:0], old)
	d.tb, d.kb = d.tokens(d.tb[:0], d.kb[:0], new)
	c := bud.child(innerMaxCost)
	d.out = d.out[:0]
	d.m = myers{bud: c, out: &d.out, v: d.m.v}
	if !c.done {
		d.m.diff(d.ka, d.kb, 0, 0)
	}
	if c.done || d.m.coarse || len(d.out) == 0 {
		bud.absorb(c)
		return nil
	}
	es := joinBySliding(d.out,
		func(i, j int) bool { return d.ka[i] == d.ka[j] },
		func(i, j int) bool { return d.kb[i] == d.kb[j] }, c)
	es = d.slideTokens(old, new, es)
	es = d.splitAtLineBreaks(old, new, es)
	es = d.mergeShortGaps(old, es)
	bud.absorb(c)
	inner := make([]InnerEdit, len(es))
	for i, e := range es {
		inner[i] = InnerEdit{
			Base:   bytetext.ByteRange{Start: d.ta[e.a0], End: d.ta[e.a1]},
			Target: bytetext.ByteRange{Start: d.tb[e.b0], End: d.tb[e.b1]},
		}
	}
	return inner
}

// tokens appends the token offsets and ids of b.
func (d *innerDiffer) tokens(starts []int, ids []uint32, b []byte) ([]int, []uint32) {
	for i := 0; i < len(b); {
		n := tokenLen(b[i:])
		starts = append(starts, i)
		ids = append(ids, d.in.Intern(b[i:i+n]))
		i += n
	}
	return append(starts, len(b)), ids
}

func isHSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\v' || c == '\f' }

func isWordRune(r rune) bool {
	if r < utf8.RuneSelf {
		return r == '_' || '0' <= r && r <= '9' || 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z'
	}
	return r != utf8.RuneError && (unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r))
}

// tokenLen returns the length of the token at the start of b, which must not
// be empty. Invalid UTF-8 bytes are single-byte tokens.
func tokenLen(b []byte) int {
	switch c := b[0]; {
	case c == '\r':
		if len(b) > 1 && b[1] == '\n' {
			return 2
		}
		return 1
	case c == '\n':
		return 1
	case isHSpace(c):
		n := 1
		for n < len(b) && isHSpace(b[n]) {
			n++
		}
		return n
	}
	r, n := utf8.DecodeRune(b)
	if !isWordRune(r) {
		return n
	}
	for n < len(b) {
		r, size := utf8.DecodeRune(b[n:])
		if !isWordRune(r) {
			break
		}
		n += size
	}
	return n
}

// slideTokens moves each pure token insertion or deletion to the position,
// among the equivalent ones, whose boundaries sit best: after whitespace or
// at a line edge. For "a, b" -> "a, x, b" it shows "x, " inserted before
// "b" rather than ", x" inserted after "a". This is VS Code's
// shiftSequenceDiffs idea (heuristicSequenceOptimizations.ts, MIT) at token
// granularity.
func (d *innerDiffer) slideTokens(old, new []byte, es []edit) []edit {
	for i, e := range es {
		if !e.pure() {
			continue
		}
		b, starts, ids, s, end := new, d.tb, d.kb, e.b0, e.b1
		if e.b0 == e.b1 {
			b, starts, ids, s, end = old, d.ta, d.ka, e.a0, e.a1
		}
		// Room to move, keeping one token from each neighbour. Gaps between
		// edits have the same length on both sides.
		lo, hi := 0, len(ids)
		if i > 0 {
			lo = s - (e.a0 - es[i-1].a1) + 1
		}
		if i+1 < len(es) {
			hi = end + (es[i+1].a0 - e.a1) - 1
		}
		up, down := 0, 0
		for up < maxSlide && s-up > lo && ids[s-up-1] == ids[end-up-1] {
			up++
		}
		for down < maxSlide && end+down < hi && ids[s+down] == ids[end+down] {
			down++
		}
		best, bestPenalty := 0, 0
		for dd := -up; dd <= down; dd++ {
			p := tokenBoundaryPenalty(b, starts, s+dd) + tokenBoundaryPenalty(b, starts, end+dd)
			if dd == -up || p < bestPenalty {
				best, bestPenalty = dd, p
			}
		}
		es[i] = e.shift(best)
	}
	return es
}

// splitAtLineBreaks rewrites a pure insertion or deletion that spans a line
// break so that whole lines stay whole. Inserting " + x\nnew line" before
// a "\n" is the same text change as inserting " + x" before that "\n" and
// "new line\n" after it; the second form shows an edited line followed by
// an added line, which is what happened. The rewrite matches the existing
// terminator to the last equal terminator inside the run.
func (d *innerDiffer) splitAtLineBreaks(old, new []byte, es []edit) []edit {
	out := make([]edit, 0, len(es))
	for i, e := range es {
		b, starts, ids, s, end := new, d.tb, d.kb, e.b0, e.b1
		if e.b0 == e.b1 {
			b, starts, ids, s, end = old, d.ta, d.ka, e.a0, e.a1
		}
		// The rewrite consumes the unchanged token after the run, and
		// must leave one before the next edit.
		room := len(d.ka) - e.a1 // unchanged tokens after e
		if i+1 < len(es) {
			room = es[i+1].a0 - e.a1 - 1
		}
		p := -1
		if e.pure() && room >= 1 && end < len(ids) && isEOLByte(b[starts[end]]) {
			for q := end - 2; q >= s; q-- {
				if ids[q] == ids[end] {
					p = q
					break
				}
			}
		}
		if p < 0 {
			out = append(out, e)
			continue
		}
		k := p - s // tokens before the matched terminator
		var first, second edit
		if e.a0 == e.a1 {
			first = edit{e.a0, e.a0, e.b0, e.b0 + k}
			second = edit{e.a0 + 1, e.a0 + 1, e.b0 + k + 1, e.b1 + 1}
		} else {
			first = edit{e.a0, e.a0 + k, e.b0, e.b0}
			second = edit{e.a0 + k + 1, e.a1 + 1, e.b0 + 1, e.b0 + 1}
		}
		if !first.empty() {
			out = append(out, first)
		}
		out = append(out, second)
	}
	return out
}

func isEOLByte(c byte) bool { return c == '\n' || c == '\r' }

// tokenBoundaryPenalty scores a boundary before token p; lower is better.
func tokenBoundaryPenalty(b []byte, starts []int, p int) int {
	if p == 0 || p == len(starts)-1 {
		return 0
	}
	prev := b[starts[p-1]]
	switch {
	case isHSpace(prev) || prev == '\n' || prev == '\r':
		return 0
	case isHSpace(b[starts[p]]):
		return 1
	}
	return 2
}

// mergeShortGaps joins two token edits separated by at most two bytes of
// unchanged text on one line, when both edits are substantial: highlighting
// "computeTotal(items" -> "calculateSum(list" as one change reads better
// than two changes around a lone "(". A simplified form of VS Code's
// removeVeryShortMatchingTextBetweenLongDiffs (MIT).
func (d *innerDiffer) mergeShortGaps(old []byte, es []edit) []edit {
	span := func(starts []int, i, j int) int { return starts[j] - starts[i] }
	big := func(e edit) bool { return max(span(d.ta, e.a0, e.a1), span(d.tb, e.b0, e.b1)) >= 4 }
	out := es[:1]
	for _, e := range es[1:] {
		last := &out[len(out)-1]
		gap := old[d.ta[last.a1]:d.ta[e.a0]]
		if len(gap) <= 2 && !bytes.ContainsAny(gap, "\r\n") && big(*last) && big(e) {
			last.a1, last.b1 = e.a1, e.b1
			continue
		}
		out = append(out, e)
	}
	return out
}
