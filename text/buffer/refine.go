package buffer

import (
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Refinement limits: a replacement is split by a line diff only if both
// sides have at most maxRefineLines lines between them and the diff needs
// at most maxRefineEdits line insertions and deletions. Beyond that it is
// kept whole, which can only cost conflicts, never a wrong merge.
const (
	maxRefineLines = 100_000
	maxRefineEdits = 512
)

// refine returns cs, a change to doc, with every multi-line replacement
// split into the line hunks a line diff finds, and everything trimmed
// (change.Set.Trim). An agent that rewrites a whole file to change lines 1
// and 4 then touches lines 1 and 4, not the human's edit on line 3.
//
// This is the minimal differ the buffer needs: Myers' greedy algorithm on
// whole lines, bounded by maxRefineEdits. Callers with better hunks (a
// histogram diff, word refinement) can submit them as separate
// replacements; refine never merges replacements.
func refine(cs change.Set, doc rope.Rope) change.Set {
	edits := cs.Edits()
	var out []change.Replace
	split := false
	for _, e := range edits {
		if e.End-e.Start < 2 || len(e.Text) < 2 || strings.IndexByte(e.Text, '\n') < 0 {
			out = append(out, e)
			continue
		}
		del := textOf(doc, e.Start, e.End)
		hunks, ok := diffLines(del, e.Text)
		if !ok {
			out = append(out, e)
			continue
		}
		split = true
		for _, h := range hunks {
			out = append(out, change.Replace{Start: e.Start + h.a0, End: e.Start + h.a1, Text: e.Text[h.b0:h.b1]})
		}
	}
	if split {
		// The hunks are a finer form of cs: sorted, separated, same effect.
		cs, _ = change.New(cs.LenBefore(), out...)
	}
	return cs.Trim(doc)
}

// hunk replaces bytes [a0, a1) of a with bytes [b0, b1) of b.
type hunk struct{ a0, a1, b0, b1 int }

// diffLines returns the hunks of a line diff turning a into b, or false if
// either has too many lines or they differ in more than maxRefineEdits
// lines. Hunks are separated by at least one equal line and start and end
// at line boundaries. The algorithm is Myers' greedy O((n+m)·d) diff (E.
// Myers, "An O(ND) Difference Algorithm and Its Variations", 1986), with
// the furthest-reaching point of each diagonal saved per step so the path
// can be walked back.
func diffLines(a, b string) ([]hunk, bool) {
	la, lb := splitLines(a), splitLines(b)
	n, m := len(la), len(lb)
	if n+m > maxRefineLines {
		return nil, false
	}
	limit := min(n+m, maxRefineEdits)
	off := limit + 1
	v := make([]int, 2*limit+3) // v[off+k]: furthest x on diagonal k = x - y
	var trace [][]int           // trace[d]: v before step d
	end := -1
	for d := 0; d <= limit && end < 0; d++ {
		trace = append(trace, slices.Clone(v))
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || k != d && v[off+k-1] < v[off+k+1] {
				x = v[off+k+1] // a line of b inserted
			} else {
				x = v[off+k-1] + 1 // a line of a deleted
			}
			y := x - k
			for x < n && y < m && la[x] == lb[y] {
				x, y = x+1, y+1
			}
			v[off+k] = x
			if x >= n && y >= m {
				end = d
				break
			}
		}
	}
	if end < 0 {
		return nil, false
	}
	// Walk back: each step d is one deleted or inserted line, from (px, py)
	// to (mx, my), followed by equal lines up to (x, y).
	type step struct{ px, py, mx, my int }
	steps := make([]step, end)
	x, y := n, m
	for d := end; d > 0; d-- {
		pv, k := trace[d], x-y
		pk := k - 1
		if k == -d || k != d && pv[off+k-1] < pv[off+k+1] {
			pk = k + 1
		}
		px := pv[off+pk]
		py := px - pk
		mx, my := px, py+1
		if pk == k-1 {
			mx, my = px+1, py
		}
		steps[d-1] = step{px, py, mx, my}
		x, y = px, py
	}
	offA, offB := lineOffsets(la), lineOffsets(lb)
	var hunks []hunk
	for i := 0; i < len(steps); {
		j := i
		for j+1 < len(steps) && steps[j+1].px == steps[j].mx && steps[j+1].py == steps[j].my {
			j++
		}
		hunks = append(hunks, hunk{offA[steps[i].px], offA[steps[j].mx], offB[steps[i].py], offB[steps[j].my]})
		i = j + 1
	}
	return hunks, true
}

// splitLines splits s after each '\n'.
func splitLines(s string) []string {
	var out []string
	for len(s) > 0 {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			out = append(out, s)
			break
		}
		out = append(out, s[:i+1])
		s = s[i+1:]
	}
	return out
}

// lineOffsets returns the byte offset of each line start, and the total.
func lineOffsets(lines []string) []int {
	off := make([]int, len(lines)+1)
	for i, l := range lines {
		off[i+1] = off[i] + len(l)
	}
	return off
}
