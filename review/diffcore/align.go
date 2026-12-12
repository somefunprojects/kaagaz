package diffcore

import (
	"bytes"

	"github.com/somefunprojects/kaagaz/review/bytetext"
)

// maxChain is the histogram cutoff: lines occurring more often than this in
// a region's base side never anchor an alignment there. A region whose
// common lines are all this frequent is handed to Myers, as in git.
const maxChain = 64

// alignLines aligns the lines of base and target on their alignment keys
// and returns the edits between them, in order. Aligned (unedited) pairs have
// equal keys but not necessarily equal bytes; see restoreExact. coarse
// reports whether the budget ran out before every region was refined.
func alignLines(base, target *bytetext.Text, alg Algorithm, bud *budget) (es []edit, coarse bool) {
	var in bytetext.Interner
	a, b := alignKeys(&in, base), alignKeys(&in, target)
	var out editList
	d := lineDiffer{a: a, b: b, bud: bud, out: &out, myers: myers{bud: bud, out: &out}}
	if alg == Histogram {
		d.hist = newHistogram(in.Len(), len(a))
	}
	d.run()
	return out, d.coarse || d.myers.coarse
}

// alignKeys interns the alignment key of every line of t. A UTF-8 BOM is
// left out of line 0's key, so adding or removing one aligns the first line
// with itself and shows as a modification of it.
func alignKeys(in *bytetext.Interner, t *bytetext.Text) []uint32 {
	keys := make([]uint32, t.Lines())
	for i := range keys {
		line := t.Line(i)
		if i == 0 {
			line = bytes.TrimPrefix(line, []byte(bytetext.UTF8BOM))
		}
		keys[i] = in.Intern(bytetext.AlignKey(line))
	}
	return keys
}

// region is a pair of key ranges still to be aligned: a[a0:a1], b[b0:b1].
type region edit

// lineDiffer runs histogram diff over a worklist of regions. Each step
// trims the common ends of a region, finds its best anchor run, and splits
// it into the parts before and after that run.
type lineDiffer struct {
	a, b   []uint32
	bud    *budget
	out    *editList
	myers  myers
	hist   *histogram // nil selects Myers for everything
	coarse bool
}

func (d *lineDiffer) run() {
	// Pop regions in file order so edits come out sorted: push the right
	// part of a split before the left.
	stack := []region{{0, len(d.a), 0, len(d.b)}}
	for len(stack) > 0 {
		r := d.trim(stack[len(stack)-1])
		stack = stack[:len(stack)-1]
		e := edit(r)
		switch {
		case r.a0 == r.a1 || r.b0 == r.b1:
			d.out.add(e) // pure insertion or deletion: nothing to align
		case !d.bud.spend(r.a1 - r.a0 + r.b1 - r.b0):
			event("align.out-of-budget")
			d.coarse = true
			d.out.add(e)
		case d.hist == nil:
			d.myers.diff(d.a[r.a0:r.a1], d.b[r.b0:r.b1], r.a0, r.b0)
		default:
			m, res := d.hist.anchor(d.a, d.b, r, d.bud)
			switch res {
			case anchored:
				stack = append(stack,
					region{m.a1, r.a1, m.b1, r.b1},
					region{r.a0, m.a0, r.b0, m.b0})
			case disjoint:
				d.out.add(e) // no line in common: replacing is exact
			case onlyFrequent:
				event("align.myers")
				d.myers.diff(d.a[r.a0:r.a1], d.b[r.b0:r.b1], r.a0, r.b0)
			case outOfBudget:
				event("align.out-of-budget")
				d.coarse = true
				d.out.add(e)
			}
		}
	}
}

// trim shrinks r by its common leading and trailing keys.
func (d *lineDiffer) trim(r region) region {
	for r.a0 < r.a1 && r.b0 < r.b1 && d.a[r.a0] == d.b[r.b0] {
		r.a0++
		r.b0++
	}
	for r.a0 < r.a1 && r.b0 < r.b1 && d.a[r.a1-1] == d.b[r.b1-1] {
		r.a1--
		r.b1--
	}
	return r
}

// histogram holds the occurrence index of a region's base side. Its tables
// are indexed by key and reset after each region, so building the index
// costs time proportional to the region, not the file.
type histogram struct {
	count []int // occurrences of each key in the region
	first []int // where each key's positions start in pos
	fill  []int // positions of each key recorded so far
	pos   []int // base positions grouped by key, ascending within a key
}

func newHistogram(keys, lines int) *histogram {
	return &histogram{
		count: make([]int, keys),
		first: make([]int, keys),
		fill:  make([]int, keys),
		pos:   make([]int, lines),
	}
}

// anchorResult says what histogram found in a region.
type anchorResult uint8

const (
	anchored     anchorResult = iota // found an anchor run
	disjoint                         // the sides share no key at all
	onlyFrequent                     // every shared key occurs > maxChain times
	outOfBudget                      // the budget ran out while searching
)

// anchor finds the run of equal keys to align first in region r: the run
// whose rarest key is least frequent in the base side, preferring longer
// runs, as in git's and JGit's histogram diff. Runs are extended both ways
// from each occurrence of a sufficiently rare key.
func (h *histogram) anchor(a, b []uint32, r region, bud *budget) (best edit, res anchorResult) {
	for i := r.a0; i < r.a1; i++ {
		h.count[a[i]]++
	}
	next := 0
	for i := r.a0; i < r.a1; i++ {
		k := a[i]
		if h.fill[k] == 0 {
			h.first[k] = next
			next += h.count[k]
		}
		h.pos[h.first[k]+h.fill[k]] = i
		h.fill[k]++
	}
	defer func() {
		for i := r.a0; i < r.a1; i++ {
			h.count[a[i]], h.fill[a[i]] = 0, 0
		}
	}()

	res = disjoint
	found := false
	bestCount := maxChain + 1
	for bi := r.b0; bi < r.b1; {
		k := b[bi]
		c := h.count[k]
		if c == 0 {
			bi++
			continue
		}
		res = onlyFrequent
		if c > maxChain {
			bi++
			continue
		}
		nextB := bi + 1
		ps := h.pos[h.first[k] : h.first[k]+c]
		for j := 0; j < len(ps); {
			m := edit{ps[j], ps[j] + 1, bi, bi + 1}
			rc := c // count of the rarest key in the run
			for m.a0 > r.a0 && m.b0 > r.b0 && a[m.a0-1] == b[m.b0-1] {
				m.a0--
				m.b0--
				rc = min(rc, h.count[a[m.a0]])
			}
			for m.a1 < r.a1 && m.b1 < r.b1 && a[m.a1] == b[m.b1] {
				rc = min(rc, h.count[a[m.a1]])
				m.a1++
				m.b1++
			}
			if !bud.spend(m.a1 - m.a0) {
				return edit{}, outOfBudget
			}
			if !found || m.a1-m.a0 > best.a1-best.a0 || rc < bestCount {
				best, bestCount, found = m, rc, true
			}
			nextB = max(nextB, m.b1)
			// Occurrences inside this run would only find sub-runs of it.
			j++
			for j < len(ps) && ps[j] < m.a1 {
				j++
			}
		}
		bi = nextB
	}
	if found {
		res = anchored
	}
	return best, res
}
