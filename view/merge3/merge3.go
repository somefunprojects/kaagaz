// Package merge3 brings another writer's change of a file into a text that
// has changes of its own: a three-way merge by lines that never guesses.
//
// Merge compares both texts with their common base. A change of theirs that
// meets or touches a change of ours is a conflict and nothing of theirs is
// returned for it. Merge's caller applies either every edit or none; Keep's
// applies the others and keeps ours where they met (ruling R40(a)).
package merge3

import "unicode/utf8"

// Edit replaces the bytes [Start, End) of ours with Text.
type Edit struct {
	Start, End int
	Text       string
}

type hunk struct{ a0, a1, b0, b1 int } // lines [a0,a1) of a become lines [b0,b1) of b

// maxCells bounds the table of the line comparison. A larger middle part is
// reported as one replacement: coarse, never wrong.
const maxCells = 4 << 20

// Merge returns the edits that make in ours the changes that lead from base
// to theirs, sorted and not overlapping, and the number of their changes
// that conflict with ours. With conflicts > 0 the edits are not the whole
// change and must not be applied.
func Merge(base, ours, theirs string) (edits []Edit, conflicts int) {
	edits, r := merge(base, ours, theirs, false)
	return edits, len(r.Kept)
}

// Lines is a range of line numbers, counted from 1, both ends included.
// A change that only deletes has From == To + 1 (the line it stood
// before).
type Lines struct{ From, To int }

// Report says what Keep did, for a note: the lines of theirs that its
// edits bring in, and the lines of ours that were kept where a change of
// theirs met them.
type Report struct {
	Changed []Lines // in theirs
	Kept    []Lines // in ours
}

// Keep is the merge of R40(a): the person's text wins where the two meet.
// It returns the edits of theirs that meet no change of ours (apply them
// all), and reports the others: there ours is kept as it is. A change of
// theirs that replaces as many lines as it puts in is taken line by line:
// only the lines a change of ours touches are kept.
func Keep(base, ours, theirs string) (edits []Edit, r Report) {
	return merge(base, ours, theirs, true)
}

// Kept returns the lines of ours where a change of theirs is not taken: a
// stretch where ours is not theirs that meets a change from base to theirs.
// It is a fact of the three texts, whatever merges led to them: a line of
// ours that is theirs already is never named, nor one theirs left as in
// base. A deletion of theirs counts where a stretch of ours begins, ends or
// stands at it (the line comparison cannot tell those apart).
func Kept(base, ours, theirs string) []Lines { return kept(base, ours, theirs, false) }

// Overwritten is Kept for a save that writes ours over theirs: the lines of
// ours where theirs held a change from base that ours does not keep. It is
// stricter about a deletion of theirs: it counts only where ours puts lines
// in at that place and changes none of theirs there; a stretch of ours that
// begins, ends or stands beside it leaves the deletion on disk. Where the
// comparison gave up (maxCells) it names none: a coarse answer would be a
// false claim.
func Overwritten(base, ours, theirs string) []Lines { return kept(base, ours, theirs, true) }

func kept(base, ours, theirs string, strict bool) []Lines {
	if ours == theirs || base == theirs {
		return nil
	}
	bl, tl := lines(base), lines(theirs)
	g, fine := diffFine(bl, tl)            // in theirs: [b0,b1)
	hs, fine2 := diffFine(tl, lines(ours)) // in theirs: [a0,a1)
	if strict && !(fine && fine2) {
		return nil
	}
	var out []Lines
	for _, h := range hs {
		for _, c := range g {
			del := c.b0 == c.b1 && h.a0 <= c.b0 && c.b0 <= h.a1
			if strict {
				del = c.b0 == c.b1 && h.a0 == c.b0 && h.a1 == c.b0
			}
			if max(h.a0, c.b0) < min(h.a1, c.b1) || del {
				out = append(out, Lines{h.b0 + 1, h.b1})
				break
			}
		}
	}
	return out
}

func merge(base, ours, theirs string, fine bool) (edits []Edit, r Report) {
	if base == theirs || ours == theirs {
		return nil, r
	}
	bl, ol, tl := lines(base), lines(ours), lines(theirs)
	a := diff(bl, ol)
	b := diff(bl, tl)
	off := make([]int, len(bl)+1) // byte offset of each base line
	for i, l := range bl {
		off[i+1] = off[i] + len(l)
	}
	ai, shift := 0, 0
	for _, h := range b {
		// our changes that end before this one begins move it
		for ai < len(a) && a[ai].a1 < h.a0 {
			shift += size(ol[a[ai].b0:a[ai].b1]) - (off[a[ai].a1] - off[a[ai].a0])
			ai++
		}
		if ai < len(a) && a[ai].a0 <= h.a1 { // meets or touches a change of ours
			x := a[ai]
			if x.a0 == h.a0 && x.a1 == h.a1 && same(ol[x.b0:x.b1], tl[h.b0:h.b1]) {
				continue // the same change on both sides: it is there already
			}
			// every change of ours that this one meets is kept
			from, to, last := x.b0, x.b1, ai
			for j := ai + 1; j < len(a) && a[j].a0 <= h.a1; j++ {
				to, last = a[j].b1, j
			}
			r.Kept = append(r.Kept, Lines{from + 1, to})
			if fine && h.a1-h.a0 == h.b1-h.b0 {
				edits = lineByLine(edits, &r, h, a[ai:last+1], bl, tl, ol, off, shift)
			}
			continue
		}
		r.Changed = append(r.Changed, Lines{h.b0 + 1, h.b1})
		old := base[off[h.a0]:off[h.a1]]
		neu := join(tl[h.b0:h.b1])
		p := 0
		for p < len(old) && p < len(neu) && old[p] == neu[p] {
			p++
		}
		for p > 0 && (p < len(old) && !utf8.RuneStart(old[p]) || p < len(neu) && !utf8.RuneStart(neu[p])) {
			p--
		}
		s := 0
		for s < len(old)-p && s < len(neu)-p && old[len(old)-1-s] == neu[len(neu)-1-s] {
			s++
		}
		for s > 0 && (!utf8.RuneStart(old[len(old)-s]) || !utf8.RuneStart(neu[len(neu)-s])) {
			s--
		}
		edits = append(edits, Edit{Start: off[h.a0] + shift + p, End: off[h.a1] + shift - s, Text: neu[p : len(neu)-s]})
	}
	return edits, r
}

// lineByLine takes a change of theirs that meets changes of ours (mine,
// in order) and replaces as many lines as it puts in, one line at a time:
// a line that no change of ours touches (covers it, or inserts right
// before or after it) becomes theirs. shift is how far base lines before
// the first of mine have moved in ours.
func lineByLine(edits []Edit, r *Report, h hunk, mine []hunk, bl, tl, ol []string, off []int, shift int) []Edit {
	for k := range h.a1 - h.a0 {
		i := h.a0 + k
		if bl[i] == tl[h.b0+k] {
			continue
		}
		at, touched := off[i]+shift, false
		for _, x := range mine {
			touched = touched || x.a0 <= i && i < x.a1 || x.a0 == x.a1 && (x.a0 == i || x.a0 == i+1)
			if x.a1 <= i { // before line i: moves it
				at += size(ol[x.b0:x.b1]) - (off[x.a1] - off[x.a0])
			}
		}
		if touched {
			continue
		}
		edits = append(edits, Edit{Start: at, End: at + len(bl[i]), Text: tl[h.b0+k]})
		n := h.b0 + k + 1
		if c := len(r.Changed); c > 0 && r.Changed[c-1].To == n-1 {
			r.Changed[c-1].To = n
		} else {
			r.Changed = append(r.Changed, Lines{n, n})
		}
	}
	return edits
}

// EndsEarly reports whether theirs looks like base cut short: what a reader
// sees of a file that a writer has truncated and not yet written to the
// end. It is true when theirs is empty and base is not, when base ends with
// a line break and theirs does not (cut inside a line), and when the last
// change from base to theirs reaches the end of both and takes away more
// lines than it puts in. A complete write can look like this too (an edit
// that deletes the last lines of a file): the caller only waits longer
// before believing it; it never refuses it.
func EndsEarly(base, theirs string) bool {
	switch {
	case base == "" || base == theirs:
		return false
	case theirs == "":
		return true
	case base[len(base)-1] == '\n' && theirs[len(theirs)-1] != '\n':
		return true
	}
	bl, tl := lines(base), lines(theirs)
	if bl[len(bl)-1] == tl[len(tl)-1] {
		return false // the last line is still there
	}
	h := diff(bl, tl)
	if len(h) == 0 {
		return false
	}
	last := h[len(h)-1]
	return last.a1 == len(bl) && last.b1 == len(tl) && last.b1-last.b0 < last.a1-last.a0
}

// Apply returns text with edits made (for tests and callers without a buffer).
func Apply(text string, edits []Edit) string {
	var out []byte
	at := 0
	for _, e := range edits {
		out = append(out, text[at:e.Start]...)
		out = append(out, e.Text...)
		at = e.End
	}
	return string(append(out, text[at:]...))
}

func lines(s string) []string {
	var out []string
	for len(s) > 0 {
		i := 0
		for i < len(s) && s[i] != '\n' {
			i++
		}
		if i < len(s) {
			i++
		}
		out = append(out, s[:i])
		s = s[i:]
	}
	return out
}

func size(l []string) int {
	n := 0
	for _, s := range l {
		n += len(s)
	}
	return n
}

func join(l []string) string {
	b := make([]byte, 0, size(l))
	for _, s := range l {
		b = append(b, s...)
	}
	return string(b)
}

func same(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// diff returns the hunks that turn a into b: sorted, never touching.
func diff(a, b []string) []hunk {
	h, _ := diffFine(a, b)
	return h
}

// diffFine is diff, and whether it compared line by line: false where the
// middle part was too large (maxCells) and is one replacement.
func diffFine(a, b []string) ([]hunk, bool) {
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	s := 0
	for s < len(a)-p && s < len(b)-p && a[len(a)-1-s] == b[len(b)-1-s] {
		s++
	}
	am, bm := a[p:len(a)-s], b[p:len(b)-s]
	n, m := len(am), len(bm)
	if n == 0 && m == 0 {
		return nil, true
	}
	if n == 0 || m == 0 || n*m > maxCells {
		return []hunk{{p, p + n, p, p + m}}, n == 0 || m == 0 // false: gave up
	}
	// longest common subsequence, by table: t[i*(m+1)+j] is its length for
	// am[i:] and bm[j:]
	t := make([]int32, (n+1)*(m+1))
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case am[i] == bm[j]:
				t[i*(m+1)+j] = t[(i+1)*(m+1)+j+1] + 1
			case t[(i+1)*(m+1)+j] >= t[i*(m+1)+j+1]:
				t[i*(m+1)+j] = t[(i+1)*(m+1)+j]
			default:
				t[i*(m+1)+j] = t[i*(m+1)+j+1]
			}
		}
	}
	var out []hunk
	i, j := 0, 0
	for i < n || j < m {
		if i < n && j < m && am[i] == bm[j] {
			i, j = i+1, j+1
			continue
		}
		h := hunk{p + i, p + i, p + j, p + j}
		for i < n || j < m {
			if i < n && j < m && am[i] == bm[j] {
				break
			}
			if j >= m || (i < n && t[(i+1)*(m+1)+j] >= t[i*(m+1)+j+1]) {
				i++
			} else {
				j++
			}
		}
		h.a1, h.b1 = p+i, p+j
		out = append(out, h)
	}
	return out, true
}
