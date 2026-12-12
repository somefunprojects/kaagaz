package marker

import (
	"slices"
)

// sweep moves marks, all at revision from, to revision to through
// changeAt(from) ... changeAt(to-1), each exactly as Mark.Through moves it.
//
// The marks' 2m ends are kept sorted by position. A replacement moves the
// ends after it by the same delta, which is added lazily to that suffix
// (a Fenwick tree of deltas over the sorted order); only the marks with an
// end inside a replacement's closed range are mapped with Mark.Map. Their
// ends land inside the replacement's new text, between the unmoved ends
// before it and the shifted ends after it, so re-sorting that block alone
// keeps the order. Replacements of a canonical set are separated by
// unchanged bytes, so no end is inside two of them.
//
// An entry that restores text (Step.Restores) may bring a ghost end back
// anywhere (Through): the marks with ghosts it revives are moved too, and
// the order is then rebuilt from scratch. Such entries (an undo, a redo, a
// moved line, over a comment's deleted text) are rare.
func sweep(marks []Mark, from, to uint64, changeAt func(i uint64) Step) {
	n := 2 * len(marks)
	ref := make([]int32, n) // sorted position -> end (2*mark + 1 for End)
	where := make([]int, n) // end -> sorted position
	base := make([]int, n)  // position = base[i] + shift(i)
	bit := make([]int, n+1) // Fenwick tree: shift(i) = sum of deltas added at <= i
	val := func(e int32) int {
		if e&1 == 1 {
			return marks[e>>1].End
		}
		return marks[e>>1].Start
	}
	order := func() {
		for i := range ref {
			ref[i] = int32(i)
		}
		slices.SortFunc(ref, func(a, b int32) int { return val(a) - val(b) })
		for i, e := range ref {
			where[e], base[i] = i, val(e)
		}
		clear(bit)
	}
	order()
	var ghosted []int32 // marks with ghosts
	// Marks with a live ghost (a byte back in the text, out of order) may
	// change at any step, anywhere: they are moved one by one with
	// Through, and their places in the order hold plain positions.
	solo := map[int32]Mark{}
	for m := range marks {
		if marks[m].gh != nil {
			ghosted = append(ghosted, int32(m))
		}
		if marks[m].live() {
			solo[int32(m)] = marks[m]
		}
	}
	add := func(i, d int) {
		for i++; i <= n; i += i & -i {
			bit[i] += d
		}
	}
	shift := func(i int) (s int) {
		for i++; i > 0; i -= i & -i {
			s += bit[i]
		}
		return s
	}
	pos := func(i int) int { return base[i] + shift(i) }
	// first returns the first sorted position whose end is at >= p (gt:
	// > p).
	first := func(p int, gt bool) int {
		return sortSearch(n, func(i int) bool {
			if gt {
				return pos(i) > p
			}
			return pos(i) >= p
		})
	}

	type block struct{ lo, hi int }
	var blocks []block
	var touched []int32 // marks
	seen := map[int32]bool{}
	for rev := from; rev < to; rev++ {
		st := changeAt(rev)
		cs := st.Changes
		edits := cs.Edits()
		if len(edits) == 0 || n == 0 {
			continue
		}
		blocks, touched = blocks[:0], touched[:0]
		clear(seen)
		for _, r := range edits {
			lo, hi := first(r.Start, false), first(r.End, true)
			blocks = append(blocks, block{lo, hi})
			for i := lo; i < hi; i++ {
				if m := ref[i] >> 1; !seen[m] {
					seen[m] = true
					touched = append(touched, m)
				}
			}
		}
		var rejoin []int32 // solo marks back in order: their real places go in
		for m, mk := range solo {
			if mk = mk.Through(st); mk.live() {
				solo[m] = mk
			} else {
				delete(solo, m)
				marks[m] = mk // (its positions are written after the flush below)
				rejoin = append(rejoin, m)
			}
		}
		// A step that puts text back may take a touched marker out of its
		// block too (a moved line's): the order is rebuilt after it.
		far := len(rejoin) > 0 || len(st.Restores) > 0
		if len(st.Restores) > 0 {
			for _, m := range ghosted {
				if _, ok := solo[m]; ok {
					continue
				}
				if mk := marks[m]; !seen[m] && mk.gh != nil {
					if _, _, _, ok := revive(mk.gh.start, st); !ok {
						if _, _, _, ok = revive(mk.gh.end, st); !ok {
							continue
						}
					}
					seen[m], far = true, true
					touched = append(touched, m)
				}
			}
		}
		// Exact moves for the touched marks, from their positions now.
		moved := make([]Mark, len(touched))
		for k, m := range touched {
			mk := marks[m]
			mk.Start, mk.End = pos(where[2*m]), pos(where[2*m+1])
			if _, ok := solo[m]; ok {
				mk.OnDelete, mk.gh = Shrink, nil // a place holder
				moved[k] = mk.Map(cs)
				moved[k].OnDelete = Collapse
				continue
			}
			moved[k] = mk.Through(st)
			if moved[k].gh != nil && mk.gh == nil {
				ghosted = append(ghosted, m)
			}
			if moved[k].live() {
				solo[m] = moved[k]
			}
		}
		// Every other end after a replacement shifts by its delta.
		for k, r := range edits {
			if d := len(r.Text) - (r.End - r.Start); d != 0 && blocks[k].hi < n {
				add(blocks[k].hi, d)
			}
		}
		if far {
			real := make([]Mark, len(rejoin))
			for i, m := range rejoin {
				real[i] = marks[m]
			}
			for i, e := range ref {
				if e&1 == 1 {
					marks[e>>1].End = pos(i)
				} else {
					marks[e>>1].Start = pos(i)
				}
			}
			for k, m := range touched {
				marks[m] = moved[k]
			}
			for i, m := range rejoin {
				marks[m] = real[i]
			}
			order()
			continue
		}
		for k, m := range touched {
			marks[m].Deleted, marks[m].gh = moved[k].Deleted, moved[k].gh
			for e := 2 * m; e <= 2*m+1; e++ {
				v := moved[k].Start
				if e&1 == 1 {
					v = moved[k].End
				}
				i := where[e]
				base[i] = v - shift(i)
			}
		}
		// Re-sort each block by its new positions.
		for _, bl := range blocks {
			if bl.hi-bl.lo < 2 {
				continue
			}
			type ev struct {
				e int32
				p int
			}
			tmp := make([]ev, 0, bl.hi-bl.lo)
			for i := bl.lo; i < bl.hi; i++ {
				tmp = append(tmp, ev{ref[i], pos(i)})
			}
			slices.SortStableFunc(tmp, func(a, b ev) int { return a.p - b.p })
			for k, x := range tmp {
				i := bl.lo + k
				ref[i], where[x.e] = x.e, i
				base[i] = x.p - shift(i)
			}
		}
	}
	for i, e := range ref {
		p := pos(i)
		if e&1 == 1 {
			marks[e>>1].End = p
		} else {
			marks[e>>1].Start = p
		}
	}
	for m, mk := range solo {
		marks[m] = mk
	}
}

// sortSearch is sort.Search.
func sortSearch(n int, f func(int) bool) int {
	lo, hi := 0, n
	for lo < hi {
		h := int(uint(lo+hi) >> 1)
		if !f(h) {
			lo = h + 1
		} else {
			hi = h
		}
	}
	return lo
}
