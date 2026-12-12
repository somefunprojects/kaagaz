// Package marker keeps ranges of a text that follow its edits: comments,
// diagnostics, diff hunks, search hits, other actors' carets.
//
// A Set is immutable, like the rope it annotates: Add and Remove return a
// new set and leave the receiver as it was, so a snapshot of a buffer can
// hold its markers at O(1) cost.
//
// # Semantics
//
// A marker is a range [Start, End] with a bias per end (Stickiness) and a
// rule for when its text is deleted (OnDelete). Mark.Map defines how a
// marker moves through a change. Through a log of changes a marker moves
// change by change: composing the changes first would give a different
// answer for markers inside rewritten text (see text/change/DECISIONS.md,
// item 3).
//
// # Representation
//
// A Set does not move its markers when the text changes. It keeps each
// marker as it was added (its stamp) and the owner's revision then; the
// owner finds a marker by ID by mapping its stamp through the changes since
// (text/buffer's Snapshot.Marker), and re-stamps the set now and then to
// bound that walk (Restamp). An edit therefore costs the markers nothing.
package marker

import (
	"errors"
	"fmt"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// ID identifies a marker within the Set lineage that created it.
type ID uint64

// Layer names the kind of a marker (comments, diagnostics, ...). The set
// only stores it; owners use it to tell their markers apart.
type Layer uint8

// Stickiness says whether a marker grows when text is inserted exactly at
// one of its ends. The four values are VS Code's TrackedRangeStickiness.
type Stickiness uint8

const (
	// NeverGrows: an insertion at either end lands outside the marker.
	NeverGrows Stickiness = iota
	// AlwaysGrows: an insertion at either end lands inside the marker.
	AlwaysGrows
	// GrowsBefore: only an insertion at the start lands inside.
	GrowsBefore
	// GrowsAfter: only an insertion at the end lands inside.
	GrowsAfter
)

// Biases returns the biases the two ends are mapped with.
func (s Stickiness) Biases() (start, end rope.Bias) {
	switch s {
	case AlwaysGrows:
		return rope.Left, rope.Right
	case GrowsBefore:
		return rope.Left, rope.Left
	case GrowsAfter:
		return rope.Right, rope.Right
	}
	return rope.Right, rope.Left
}

// OnDelete says what happens to a marker when all of its text is deleted:
// every byte of a non-empty marker, or the bytes on both sides of an empty
// one, removed by a single replacement.
type OnDelete uint8

const (
	// Shrink moves both ends as positions, which leaves an empty marker
	// (or one spanning the inserted text, if the ends grow into it).
	Shrink OnDelete = iota
	// Collapse leaves an empty marker before any inserted text and sets
	// Deleted, which stays set unless an undo, redo or move puts the same
	// bytes back (Through; comments on text that is gone).
	Collapse
)

// Spec describes a marker to add.
type Spec struct {
	Start, End int
	Layer      Layer
	Stick      Stickiness
	OnDelete   OnDelete
	Data       uint64 // owner's handle, e.g. a comment or diagnostic index
}

// Mark is a marker as it currently is.
type Mark struct {
	Spec
	ID      ID
	Deleted bool // its text is deleted, under OnDelete == Collapse (Through may bring it back)
	gh      *ghosts
}

// ErrSpec reports an invalid Spec.
var ErrSpec = errors.New("marker: invalid spec")

func (s Spec) check() error {
	switch {
	case s.Start < 0 || s.End < s.Start:
		return fmt.Errorf("%w: range [%d, %d]", ErrSpec, s.Start, s.End)
	case s.Stick > GrowsAfter:
		return fmt.Errorf("%w: stickiness %d", ErrSpec, s.Stick)
	case s.OnDelete > Collapse:
		return fmt.Errorf("%w: on-delete mode %d", ErrSpec, s.OnDelete)
	}
	return nil
}

// Map returns m moved through cs. Its ends move as cs.MapRange moves
// them, with the biases of m.Stick; then, if all of m's text was deleted,
// m.OnDelete applies. It panics if m does not fit cs.
func (m Mark) Map(cs change.Set) Mark {
	sb, eb := m.Stick.Biases()
	if m.OnDelete == Collapse && covered(cs, m.Start, m.End) {
		p, _ := cs.MapPos(m.Start, rope.Left, change.Simple)
		m.Start, m.End, m.Deleted = p, p, true
		return m
	}
	m.Start, m.End, _ = cs.MapRange(m.Start, m.End, sb, eb)
	return m
}

// covered reports whether one replacement of cs deletes all of [start,
// end): every byte of a non-empty range, or both neighbours of an empty
// one. Replacements of a canonical set are separated by unchanged bytes,
// so both ends must fall in the same one, which is when they map to the
// same place.
func covered(cs change.Set, start, end int) bool {
	if start == end {
		_, ok := cs.MapPos(start, rope.Left, change.TrackDel)
		return !ok
	}
	a, okA := cs.MapPos(start, rope.Left, change.TrackAfter)
	b, okB := cs.MapPos(end, rope.Left, change.TrackBefore)
	return !okA && !okB && a == b
}
