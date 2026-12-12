package reviewdoc

import (
	"bytes"
	"maps"
	"slices"
)

// A mark changes the state of few items: the item it is of, and the items
// near the places of the marks it adds, replaces or removes (a lapsed mark
// is shown on them). local builds the document after a mark from the one
// before by settling those items alone, the way assemble would; every other
// item, row and index is the earlier document's (shared, immutable). The
// work is in the items of the files whose marks changed, not in the
// review's size, but for copying the slices of pointers (Items, Rows,
// bySeq) and the sorted marks: memory moves, no per-item work.
// zz_local_equiv_test.go holds local to a full build after random marks.

// pathMarks finds the stored marks near an item's place without reading
// every mark, nor every mark of the item's file: by the place's old path
// and by its new path (Place.near needs one of them equal), and within a
// path by the byte range of the marks with line hunks (spans, as
// placeIndex finds items: bounded by the answer, whatever the ranges). The session keeps it with its document: built at each build,
// changed with each mark, dropped at the next build. A path's range index
// is built again, once, at the first query after its marks changed: a bulk
// mark of K items of one file sorts the file's marks once, not K times.
type pathMarks struct {
	old, new map[string]*markBucket
}

// markBucket is the marks recorded at one path: their places by content
// id, and (built at need) the hunk marks by Place.Start in an interval
// index, and the marks without hunks.
type markBucket struct {
	set    map[ContentID]Place
	built  bool
	meta   []ContentID
	hunks  []ContentID // by places' Start
	ranges *spans      // the hunks' base ranges
}

func indexMarks(marks []Mark) *pathMarks {
	pm := &pathMarks{old: map[string]*markBucket{}, new: map[string]*markBucket{}}
	for i := range marks {
		pm.add(&marks[i])
	}
	return pm
}

func (pm *pathMarks) add(m *Mark) {
	put := func(at map[string]*markBucket, path string) {
		if path == "" {
			return
		}
		b := at[path]
		if b == nil {
			b = &markBucket{set: map[ContentID]Place{}}
			at[path] = b
		}
		b.set[m.Content] = m.Place
		b.built = false
	}
	put(pm.old, m.Place.OldPath)
	put(pm.new, m.Place.NewPath)
}

func (pm *pathMarks) remove(m *Mark) {
	drop := func(at map[string]*markBucket, path string) {
		if b := at[path]; b != nil {
			delete(b.set, m.Content)
			b.built = false
			if len(b.set) == 0 {
				delete(at, path)
			}
		}
	}
	drop(pm.old, m.Place.OldPath)
	drop(pm.new, m.Place.NewPath)
}

func (b *markBucket) build() {
	if b.built {
		return
	}
	b.meta, b.hunks = b.meta[:0], b.hunks[:0]
	for c, p := range b.set {
		if p.Hunks {
			b.hunks = append(b.hunks, c)
		} else {
			b.meta = append(b.meta, c)
		}
	}
	slices.SortFunc(b.hunks, func(x, y ContentID) int {
		if d := b.set[x].Start - b.set[y].Start; d != 0 {
			return d
		}
		return bytes.Compare(x[:], y[:])
	})
	starts, ends := make([]int, len(b.hunks)), make([]int, len(b.hunks))
	for i, c := range b.hunks {
		p := b.set[c]
		starts[i], ends[i] = p.Start, p.End
	}
	b.ranges = newSpans(starts, ends)
	b.built = true
}

// near appends to out the content ids of b's marks whose places may be
// near q: the hunk marks overlapping q's range, or the marks without hunks.
func (b *markBucket) near(q Place, out []ContentID) []ContentID {
	if b == nil {
		return out
	}
	b.build()
	if !q.Hunks {
		return append(out, b.meta...)
	}
	b.ranges.overlap(q.Start, q.End, func(i int) { out = append(out, b.hunks[i]) })
	return out
}

// near calls yield, in content id order, for each mark of marks recorded
// near an item at place q (Place.near).
func (pm *pathMarks) near(q Place, marks []Mark, yield func(*Mark)) {
	var cs []ContentID
	if q.OldPath != "" {
		cs = pm.old[q.OldPath].near(q, cs)
	}
	if q.NewPath != "" {
		cs = pm.new[q.NewPath].near(q, cs)
	}
	slices.SortFunc(cs, func(a, b ContentID) int { return bytes.Compare(a[:], b[:]) })
	cs = slices.Compact(cs)
	for _, c := range cs {
		if m := findMark(marks, c); m != nil && m.Place.near(q) {
			yield(m)
		}
	}
}

// findMark is the mark of marks (sorted by content id, one per id) with
// content id c, or nil.
func findMark(marks []Mark, c ContentID) *Mark {
	i, ok := slices.BinarySearchFunc(marks, c, func(m Mark, c ContentID) int { return bytes.Compare(m.Content[:], c[:]) })
	if !ok {
		return nil
	}
	return &marks[i]
}

// withChanges is marks (sorted by content id, one per id) with each of ch
// put in (a mark) or taken out (nil): one pass, a new slice.
func withChanges(marks []Mark, ch map[ContentID]*Mark) []Mark {
	keys := slices.SortedFunc(maps.Keys(ch), func(a, b ContentID) int { return bytes.Compare(a[:], b[:]) })
	out := make([]Mark, 0, len(marks)+len(keys))
	i := 0
	for _, c := range keys {
		for i < len(marks) && bytes.Compare(marks[i].Content[:], c[:]) < 0 {
			out = append(out, marks[i])
			i++
		}
		if i < len(marks) && marks[i].Content == c {
			i++ // replaced or removed
		}
		if m := ch[c]; m != nil {
			out = append(out, *m)
		}
	}
	return append(out, marks[i:]...)
}

// applies reports whether stored mark m applies to an item of the build
// (resolve's rule).
func (fr *frame) applies(m *Mark) bool {
	seq, ok := fr.content[m.Content]
	if !ok {
		return false
	}
	it := fr.built[seq]
	return it.Unmarkable == "" && m.Old == it.Old && m.New == it.New && !m.FromFold()
}

// local is d0 with marks (sorted, one per content id; pm indexes them) in
// place of its own, where changed holds each content id whose stored mark
// changed, with its mark in d0 (nil if it had none). d0's frame must be
// local. d0 is not changed.
func local(d0 *Doc, marks []Mark, pm *pathMarks, changed map[ContentID]*Mark) *Doc {
	fr := d0.fr
	d := *d0
	d.Marks = marks
	d.Items, d.Rows, d.bySeq = slices.Clone(d0.Items), slices.Clone(d0.Rows), slices.Clone(d0.bySeq)

	// the items whose state a changed mark may decide
	affected := map[int]bool{}
	near := func(p Place) {
		d.places.near(p, func(t *Item) { affected[t.seq] = true })
	}
	for c, old := range changed {
		if seq, ok := fr.content[c]; ok {
			affected[seq] = true
		}
		if old != nil {
			near(old.Place)
		}
		if m := findMark(marks, c); m != nil {
			near(m.Place)
		}
	}
	sections := map[Section]int{}
	var flipped []*Item
	var rows []int // the rows that differ from d0's (Since)
	for _, seq := range slices.Sorted(maps.Keys(affected)) {
		cur := d.bySeq[seq]
		n := settle(&d, pm, cur)
		if n == cur {
			continue
		}
		d.bySeq[seq], d.Items[fr.pos[seq]], d.Rows[fr.row[seq]] = n, n, &ItemRow{Item: n}
		rows = append(rows, fr.row[seq])
		d.applies += d.prog.count(n, 1) - d.prog.count(cur, -1)
		if n.State == Reviewed {
			sections[n.Section()]++
		}
		if cur.State == Reviewed {
			sections[cur.Section()]--
		}
		if (n.State == Reviewed) != (cur.State == Reviewed) {
			flipped = append(flipped, n)
		}
	}
	for sec, delta := range sections {
		if delta == 0 {
			continue
		}
		at := fr.section[sec]
		h := *d.Rows[at].(*SectionHeader)
		h.Reviewed += delta
		d.Rows[at] = &h
		rows = append(rows, at)
	}

	// The lapsed marks whose listing may change: the changed ones, and
	// those near an item a mark now applies to or no longer does.
	cand := map[ContentID]bool{}
	for c := range changed {
		cand[c] = true
	}
	for _, it := range flipped {
		pm.near(it.place(), marks, func(m *Mark) { cand[m.Content] = true })
	}
	listed := make([]Mark, 0, len(d0.Orphans)+len(cand))
	for _, m := range d0.Orphans {
		if !cand[m.Content] {
			listed = append(listed, m)
		}
	}
	for c := range cand {
		m := findMark(marks, c)
		if m == nil || fr.applies(m) {
			continue
		}
		flagged := false
		d.places.near(m.Place, func(t *Item) { flagged = flagged || d.bySeq[t.seq].State != Reviewed })
		if !flagged {
			listed = append(listed, *m)
		}
	}
	slices.SortFunc(listed, func(a, b Mark) int { return bytes.Compare(a.Content[:], b.Content[:]) })
	if len(listed) == 0 {
		listed = nil
	}
	tail := -1
	if !slices.Equal(listed, d0.Orphans) {
		d.Orphans = listed
		tail = lapsedRowAt(d.Rows)             // the lapsed marks' row comes, goes or changes; the ignored line after it moves
		d.Rows = withLapsedRow(d.Rows, listed) // before the ignored line, which stays last
	}
	d.stepFrom(d0, rows, tail)
	d.prog.Lapsed = len(marks) - d.applies
	d.prog.LapsedListed = len(d.Orphans)
	d.prog.LapsedOnItems = d.prog.Lapsed - d.prog.LapsedListed
	return &d
}

// settle is item cur with the state the marks of d give it (resolve's
// rules), cur itself when that is its state already.
func settle(d *Doc, pm *pathMarks, cur *Item) *Item {
	var st State
	var mk *Mark
	var lapsed []Mark
	if m := findMark(d.Marks, cur.Content); m != nil && d.fr.applies(m) {
		mk, st = m, Reviewed
	} else {
		pm.near(cur.place(), d.Marks, func(m *Mark) {
			if !d.fr.applies(m) {
				lapsed = append(lapsed, *m)
			}
		})
		switch {
		case cur.Unmarkable != "":
			st = Unmarkable
		case len(lapsed) > 0:
			st = Lapsed
		default:
			st = Unreviewed
		}
	}
	sameMark := (mk == nil) == (cur.Mark == nil) && (mk == nil || *mk == *cur.Mark)
	if st == cur.State && sameMark && slices.Equal(lapsed, cur.Lapsed) {
		return cur
	}
	n := *cur
	n.State, n.Mark, n.Lapsed = st, mk, lapsed
	return &n
}

// count adds item it to p's counts (sign 1) or takes it out (-1), as
// countProgress counts, and returns how many marks it applies (0 or 1).
func (p *Progress) count(it *Item, sign int) int {
	if !counted(it) {
		p.outside(it, sign)
		return 0
	}
	p.Total += sign
	switch it.State {
	case Reviewed:
		p.Reviewed += sign
		return 1
	case Lapsed:
		p.LapsedItems += sign
	case Unmarkable:
		p.Unmarkable += sign
	default:
		p.Unreviewed += sign
	}
	return 0
}

// rebuilt is d0 assembled again with marks, from its build's items (copies:
// d0's are not changed): for a frame that is not local. No item is derived
// again.
func rebuilt(d0 *Doc, marks []Mark, o Options) *Doc {
	items := make([]*Item, len(d0.fr.built))
	for i, it := range d0.fr.built {
		c := *it
		c.State, c.Mark, c.Lapsed = Unreviewed, nil, nil
		items[i] = &c
	}
	return assembleClean(d0.Ledger, d0.Scope, items, marks, o)
}
