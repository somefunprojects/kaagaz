package buffer

import (
	"cmp"
	"slices"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// restores returns the claims of rs that hold for e, the entry being
// committed after log, whose text is after: [From, To) lies in one
// replacement of entry Entry (e itself for 0) and is deleted by it, and
// the same bytes are at [At, At+To-From). A claim is cut to the parts e
// inserted. Entry 0 becomes e.Rev. Anything else is dropped: a comment
// then stays detached rather than land on other text.
func restores(log entryLog, e *Entry, after rope.Rope, rs []marker.Restore) []marker.Restore {
	if len(rs) == 0 {
		return nil
	}
	ins := e.Inverse.Edits() // in the text after e: what e inserted, and what it deleted
	// Each entry's replacements, read once: an undo of a replace-all claims
	// hundreds of thousands of pieces, found here by binary search.
	type edits struct{ ch, inv []change.Replace }
	byEntry := map[*Entry]edits{e: {e.Changes.Edits(), ins}}
	var out []marker.Restore
	for _, r := range rs {
		x := e
		if r.Entry != 0 {
			if r.Entry >= uint64(e.Rev) {
				continue
			}
			x = log.at(int(r.Entry) - 1)
		}
		n := r.To - r.From
		if n <= 0 || r.At < 0 || r.At+n > after.Len() {
			continue
		}
		xe, seen := byEntry[x]
		if !seen {
			xe = edits{x.Changes.Edits(), x.Inverse.Edits()}
			byEntry[x] = xe
		}
		k, _ := slices.BinarySearchFunc(xe.ch, r.To, func(d change.Replace, to int) int { return cmp.Compare(d.End, to) })
		if k == len(xe.ch) || xe.ch[k].Start > r.From {
			continue // not text that entry deleted
		}
		d := xe.ch[k]
		deleted := xe.inv[k].Text[r.From-d.Start : r.To-d.Start]
		// Only the part this entry inserted (Apply trims text an undo
		// rewrites with itself, so a claim can reach past what is new).
		for j, _ := slices.BinarySearchFunc(ins, r.At, func(d change.Replace, at int) int { return cmp.Compare(d.End, at+1) }); j < len(ins) && ins[j].Start < r.At+n; j++ {
			d := ins[j]
			a, z := max(r.At, d.Start), min(r.At+n, d.End)
			if a >= z || textOf(after, a, z) != deleted[a-r.At:z-r.At] {
				continue
			}
			p := marker.Restore{Entry: r.Entry, From: r.From + a - r.At, To: r.From + z - r.At, At: a}
			if p.Entry == 0 {
				p.Entry = uint64(e.Rev)
			}
			out = append(out, p)
		}
	}
	// By entry and From: markers search them (marker.Step.Restores).
	byKey := func(a, b marker.Restore) int {
		return cmp.Or(cmp.Compare(a.Entry, b.Entry), cmp.Compare(a.From, b.From))
	}
	if !slices.IsSortedFunc(out, byKey) { // an undo's usually come sorted
		slices.SortStableFunc(out, byKey)
	}
	return out
}

// selfRestore reports whether rs claims text the Tx deletes itself: a move.
func selfRestore(rs []marker.Restore) bool {
	for _, r := range rs {
		if r.Entry == 0 {
			return true
		}
	}
	return false
}

// withoutNoops is cs without the replacements that rewrite text with
// itself whole, keeping any replacement that a Restore claim references
// as deleted (Entry 0) or inserted (so a multi-cursor move across
// identical lines keeps its merged replacement and every comment's
// restore holds).
func withoutNoops(cs change.Set, text rope.Rope, rs []marker.Restore) change.Set {
	edits := cs.Edits()
	noop := make([]bool, len(edits))
	hasNoop := false
	for i, r := range edits {
		if r.End-r.Start == len(r.Text) && textOf(text, r.Start, r.End) == r.Text {
			noop[i] = true
			hasNoop = true
		}
	}
	if !hasNoop {
		return cs
	}
	if len(rs) > 0 {
		// Precompute each edit's range in the text after cs (sorted, disjoint).
		afterStart := make([]int, len(edits))
		afterEnd := make([]int, len(edits))
		delta := 0
		for i, r := range edits {
			afterStart[i] = r.Start + delta
			afterEnd[i] = afterStart[i] + len(r.Text)
			delta += len(r.Text) - (r.End - r.Start)
		}
		for _, res := range rs {
			n := res.To - res.From
			if n <= 0 {
				continue
			}
			if res.Entry == 0 {
				k, _ := slices.BinarySearchFunc(edits, res.From, func(d change.Replace, from int) int { return cmp.Compare(d.End, from+1) })
				for ; k < len(edits) && edits[k].Start < res.To; k++ {
					noop[k] = false
				}
			}
			k, _ := slices.BinarySearchFunc(afterEnd, res.At, func(end, at int) int { return cmp.Compare(end, at+1) })
			for ; k < len(edits) && afterStart[k] < res.At+n; k++ {
				noop[k] = false
			}
		}
	}
	kept := make([]change.Replace, 0, len(edits))
	for i, r := range edits {
		if !noop[i] {
			kept = append(kept, r)
		}
	}
	if len(kept) == len(edits) {
		return cs
	}
	out, err := change.New(cs.LenBefore(), kept...)
	if err != nil {
		return cs
	}
	return out
}
