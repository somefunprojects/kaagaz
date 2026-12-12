package buffer

import (
	"cmp"
	"math/rand/v2"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/internal/grapheme"
)

// alphabet mixes ASCII, multi-byte runes, emoji and line endings, so that
// offsets must respect rune boundaries and CRLF.
var alphabet = []string{"a", "b", "c", " ", "\n", "\r\n", "\r", "é", "€", "😀", "\t", "x", "y"}

func randText(r *rand.Rand, n int) string {
	var b strings.Builder
	for range n {
		b.WriteString(alphabet[r.IntN(len(alphabet))])
	}
	return b.String()
}

// runeOff returns a random offset of s on a rune boundary, at or after lo.
func runeOff(r *rand.Rand, s string, lo int) int {
	if lo >= len(s) {
		return len(s)
	}
	off := lo + r.IntN(len(s)-lo+1)
	for off < len(s) && !utf8.RuneStart(s[off]) {
		off++
	}
	return off
}

// randEdits returns 1..3 random non-overlapping replacements of s on rune
// boundaries, mostly small.
func randEdits(r *rand.Rand, s string) []change.Replace {
	var out []change.Replace
	pos := 0
	for range 1 + r.IntN(3) {
		if pos > len(s) {
			break
		}
		start := runeOff(r, s, pos)
		end := start
		if r.IntN(2) == 0 {
			end = start
			for range r.IntN(4) {
				if end < len(s) {
					_, n := utf8.DecodeRuneInString(s[end:])
					end += n
				}
			}
		}
		out = append(out, change.Replace{Start: start, End: end, Text: randText(r, r.IntN(4))})
		pos = end + 1
	}
	return out
}

func randSet(r *rand.Rand, s string) change.Set {
	cs, err := change.New(len(s), randEdits(r, s)...)
	if err != nil {
		panic(err)
	}
	return cs
}

// applyNaive applies cs to s with string slicing.
func applyNaive(s string, cs change.Set) string {
	var b strings.Builder
	pos := 0
	for _, e := range cs.Edits() {
		b.WriteString(s[pos:e.Start])
		b.WriteString(e.Text)
		pos = e.End
	}
	b.WriteString(s[pos:])
	return b.String()
}

// merge3 is the reference merge of two non-conflicting changes l and x to
// base: walk base, emitting replacements' texts in the order of their
// ranges (start, then end, then l before x), and skipping what either
// deletes. It shares the ordering rule with change.Map, so it checks the
// buffer's plumbing, not the rule; the identity oracle (identity_test.go)
// checks the rule independently.
func merge3(base string, l, x []change.Replace) string {
	type ev struct {
		change.Replace
		side int
	}
	var evs []ev
	for _, e := range l {
		evs = append(evs, ev{e, 0})
	}
	for _, e := range x {
		evs = append(evs, ev{e, 1})
	}
	slices.SortStableFunc(evs, func(a, b ev) int { return cmp.Or(a.Start-b.Start, a.End-b.End, a.side-b.side) })
	var b strings.Builder
	pos := 0
	for _, e := range evs {
		if e.Start > pos {
			b.WriteString(base[pos:e.Start])
			pos = e.Start
		}
		b.WriteString(e.Text)
		pos = max(pos, e.End)
	}
	b.WriteString(base[pos:])
	return b.String()
}

// conflicts reports whether two replacements of one text conflict, by the
// rule of design §4.9, written out naively.
func conflicts(e, f change.Replace) bool {
	shared := max(e.Start, f.Start) < min(e.End, f.End)
	inside := func(ins, del change.Replace) bool {
		return ins.Start == ins.End && del.Start < ins.Start && ins.Start < del.End
	}
	return shared || inside(e, f) || inside(f, e)
}

// wordConflictModel is the stated-range rule written naively: hunk i
// (trimmed from a stated replacement) conflicts with a replacement of l
// that does not overlap it, lies within the stated range or touches it,
// and lies in one word of base with it: every seam from the one to the
// other is inside one word or grapheme cluster.
func wordConflictModel(hunks, stated, l []change.Replace, base string) map[int]bool {
	out := map[int]bool{}
	for i, e := range hunks {
		for _, st := range stated {
			if st.Start > e.Start || e.End > st.End || st.Start == e.Start && st.End == e.End {
				continue
			}
			for _, f := range l {
				if conflicts(e, f) || f.End < st.Start || f.Start > st.End {
					continue
				}
				lo, hi := f.End, e.Start
				if f.End > e.Start {
					lo, hi = e.End, f.Start
				}
				all := true
				for p := lo; p <= hi; p++ {
					if p < len(base) && !utf8.RuneStart(base[p]) {
						continue // inside a rune: not a seam
					}
					if p == 0 || p >= len(base) || !grapheme.SameWord(base[:p], base[p:]) {
						all = false
						break
					}
				}
				if all {
					out[i] = true
				}
			}
		}
	}
	return out
}
