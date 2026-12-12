package marker

import (
	"cmp"
	"iter"
	"slices"

	"github.com/somefunprojects/kaagaz/sumtree"
	"github.com/somefunprojects/kaagaz/text/change"
)

// Set is an immutable collection of markers over one text. The zero value
// is empty. Copying a Set is O(1) and copies are independent.
//
// A Set holds each marker as it was stamped (when added, or at the last
// Restamp) and the owner's revision then, ordered by ID. It never moves
// them itself: the marker now is its stamp mapped with Mark.Map through
// the owner's changes since that revision.
type Set struct {
	stamps sumtree.Tree[stamp, stampSum]
	next   ID // last ID issued
}

// stamp records a marker as it was at the owner's revision rev.
type stamp struct {
	rev  uint64
	mark Mark
}

type stampSum struct {
	count int
	maxID ID
}

func (a stampSum) Add(b stampSum) stampSum { return stampSum{a.count + b.count, max(a.maxID, b.maxID)} }

func (s stamp) Summary() stampSum { return stampSum{1, s.mark.ID} }

// Len returns the number of markers.
func (s Set) Len() int { return s.stamps.Len() }

// Add returns s with a new marker, and the marker. rev is the owner's
// revision of the text the spec's range refers to; Stamp returns it. The
// caller checks that the range fits the text. Cost: O(log m).
func (s Set) Add(spec Spec, rev uint64) (Set, Mark, error) {
	if err := spec.check(); err != nil {
		return s, Mark{}, err
	}
	s.next++
	mk := Mark{Spec: spec, ID: s.next}
	s.stamps = s.stamps.Splice(s.stamps.Len(), s.stamps.Len(), stamp{rev, mk}) // IDs only grow
	return s, mk, nil
}

// Remove returns s without the marker id, and reports whether it was
// there. Cost: O(log m).
func (s Set) Remove(id ID) (Set, bool) {
	c := s.seek(id)
	if st, ok := c.Item(); !ok || st.mark.ID != id {
		return s, false
	}
	s.stamps = s.stamps.Splice(c.Index(), c.Index()+1)
	return s, true
}

func (s Set) seek(id ID) sumtree.Cursor[stamp, stampSum] {
	return s.stamps.Seek(func(st stampSum) bool { return st.maxID >= id })
}

// Stamp returns the marker with id as it was stamped, and the owner's
// revision then: the one passed to Add, or to the last Restamp that
// reached the marker. ok is false if there is no such marker.
func (s Set) Stamp(id ID) (rev uint64, mk Mark, ok bool) {
	c := s.seek(id)
	st, found := c.Item()
	if !found || st.mark.ID != id {
		return 0, Mark{}, false
	}
	return st.rev, st.mark, true
}

// Restamp returns s with every marker stamped at revision rev: its stamp
// moved with Mark.Through through the owner's entries since, where
// changeAt(i) is the entry from revision i to i+1. Finding a marker by ID then walks
// only the changes after rev. Markers stamped at the same revision move
// together in one sweep per change (see sweep), so the cost is about
// O(m log m) plus, per change and group, O(k log² m) for its k
// replacements and the markers they touch, not O(m) per change. Meant to
// run off the writer's path (see WithStamps).
func (s Set) Restamp(rev uint64, changeAt func(i uint64) change.Set) Set {
	return s.RestampSteps(rev, func(i uint64) Step { return Step{Changes: changeAt(i)} })
}

// RestampSteps is Restamp through log entries (Step) rather than bare
// changes, so ghosts are kept and revived (Mark.Through) as the owner's
// Snapshot.Marker would: the owner's re-stamp uses this one.
func (s Set) RestampSteps(rev uint64, changeAt func(i uint64) Step) Set {
	stamps := s.all()
	moveTo(stamps, rev, changeAt)
	s.stamps = sumtree.FromSlice(stamps)
	return s
}

// LayerAt returns the markers of layer as they are at revision rev (the
// stamps moved as RestampSteps moves them, ghosts and all, returned
// Plain), in order of Start, then ID. Cost:
// that of Restamp, for this layer's markers only.
func (s Set) LayerAt(layer Layer, rev uint64, changeAt func(i uint64) Step) []Mark {
	var stamps []stamp
	for _, st := range s.all() {
		if st.mark.Layer == layer {
			stamps = append(stamps, st)
		}
	}
	moveTo(stamps, rev, changeAt)
	out := make([]Mark, len(stamps))
	for i, st := range stamps {
		out[i] = st.mark.Plain()
	}
	slices.SortFunc(out, func(a, b Mark) int { return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(a.ID, b.ID)) })
	return out
}

// moveTo moves stamps (in ID order) to revision rev in place, one sweep
// per group of equal stamp revisions.
func moveTo(stamps []stamp, rev uint64, changeAt func(i uint64) Step) {
	// Group by stamp revision, keeping ID order within a group.
	order := make([]int, len(stamps))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(stamps[a].rev, stamps[b].rev) })
	for g := 0; g < len(order); {
		r := stamps[order[g]].rev
		e := g
		for e < len(order) && stamps[order[e]].rev == r {
			e++
		}
		if r < rev {
			marks := make([]Mark, e-g)
			for k, i := range order[g:e] {
				marks[k] = stamps[i].mark
			}
			sweep(marks, r, rev, changeAt)
			for k, i := range order[g:e] {
				stamps[i] = stamp{rev, marks[k]}
			}
		}
		g = e
	}
}

// Stamps yields every marker as stamped, with the owner's revision then,
// in ID order.
func (s Set) Stamps() iter.Seq2[uint64, Mark] {
	return func(yield func(uint64, Mark) bool) {
		for c := s.stamps.Seek(func(stampSum) bool { return true }); ; c.Next() {
			st, ok := c.Item()
			if !ok || !yield(st.rev, st.mark) {
				return
			}
		}
	}
}

// all returns the stamps in ID order.
func (s Set) all() []stamp {
	out := make([]stamp, 0, s.Len())
	for c := s.stamps.Seek(func(stampSum) bool { return true }); ; c.Next() {
		st, ok := c.Item()
		if !ok {
			return out
		}
		out = append(out, st)
	}
}

// WithStamps returns s with each marker's stamp replaced by its stamp in
// restamped (a Restamp of an earlier version of this set) where that one
// is newer. Markers added since keep their own stamps, and markers removed
// since stay removed, so a re-stamp is never lost to an unrelated add or
// remove. Cost: O(m).
func (s Set) WithStamps(restamped Set) Set {
	cur, fresh := s.all(), restamped.all()
	changed := false
	j := 0
	for i, st := range cur {
		for j < len(fresh) && fresh[j].mark.ID < st.mark.ID {
			j++
		}
		if j < len(fresh) && fresh[j].mark.ID == st.mark.ID && fresh[j].rev > st.rev {
			cur[i], changed = fresh[j], true
		}
	}
	if changed {
		s.stamps = sumtree.FromSlice(cur)
	}
	return s
}

// Layer returns the IDs of the markers of layer l, in ID order. Cost: O(m).
func (s Set) Layer(l Layer) iter.Seq[ID] {
	return func(yield func(ID) bool) {
		for _, st := range s.all() {
			if st.mark.Layer == l && !yield(st.mark.ID) {
				return
			}
		}
	}
}
