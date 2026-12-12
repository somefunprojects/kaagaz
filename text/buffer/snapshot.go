package buffer

import (
	"fmt"
	"iter"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Snapshot is the immutable state of a buffer at one revision: its text,
// markers, format and the log that led to it. Snapshots are safe for
// concurrent use and never change; holding one costs nothing but the
// memory of what has changed since.
type Snapshot struct {
	text     rope.Rope
	rev      Rev
	format   Format
	markers  marker.Set
	queries  *markerQueries // QueryMarkers' answers for this snapshot; nil: not kept
	log      entryLog       // log.at(i).Rev == i+1
	readOnly roWhy
	raw      string // the file's bytes, for a read-only buffer
}

// Text returns the text.
func (s *Snapshot) Text() rope.Rope { return s.text }

// Rev returns the revision.
func (s *Snapshot) Rev() Rev { return s.rev }

// Format returns how the text is encoded on disk.
func (s *Snapshot) Format() Format { return s.format }

// Markers returns the markers. A snapshot rebuilt by SnapshotAt or At has
// none.
func (s *Snapshot) Markers() marker.Set { return s.markers }

// ReadOnly reports whether the buffer refuses edits: its file could not be
// decoded losslessly, so Text shows it with U+FFFD for the bad bytes and
// Save writes the original bytes back, or Buffer.Fix made it read-only.
func (s *Snapshot) ReadOnly() bool { return s.readOnly != 0 }

// Fixed reports whether the buffer was made read-only whatever its text
// (Buffer.Fix), not only for bytes it could not decode.
func (s *Snapshot) Fixed() bool { return s.readOnly&roFixed != 0 }

// BadBytes reports whether the snapshot's file could not be decoded
// losslessly (Text shows U+FFFD for the bad bytes, Encode writes the
// original bytes back).
func (s *Snapshot) BadBytes() bool { return s.readOnly&roBytes != 0 }

// roWhy is a bitmask of why a snapshot refuses edits: its bytes, Fix, or both.
type roWhy uint8

const (
	roNone  roWhy = 0
	roBytes roWhy = 1 << 0
	roFixed roWhy = 1 << 1
)

// Entry returns the log entry that produced revision rev (1 <= rev <=
// Rev()).
func (s *Snapshot) Entry(rev Rev) (Entry, bool) {
	if rev == 0 || rev > s.rev {
		return Entry{}, false
	}
	return *s.log.at(int(rev) - 1), true
}

// Entries returns the log entries after revision after, up to Rev(), in
// order. It yields nothing if after >= Rev().
func (s *Snapshot) Entries(after Rev) iter.Seq[Entry] {
	return func(yield func(Entry) bool) {
		if after >= s.rev {
			return
		}
		for i := int(after); i < int(s.rev); i++ {
			if !yield(*s.log.at(i)) {
				return
			}
		}
	}
}

// lenAt returns the length of the text at revision rev <= s.rev.
func (s *Snapshot) lenAt(rev Rev) int {
	if rev == s.rev {
		return s.text.Len()
	}
	return s.log.at(int(rev)).Changes.LenBefore()
}

// At returns the text at revision rev <= Rev(), rebuilt by undoing the log
// entries after it: O(E log n) for E entries. Buffer.SnapshotAt is
// cheaper for pinned revisions.
func (s *Snapshot) At(rev Rev) (*Snapshot, error) {
	if rev > s.rev {
		return nil, fmt.Errorf("%w: %d, snapshot at %d", ErrRev, rev, s.rev)
	}
	if rev == s.rev {
		return s, nil
	}
	return replay(s, s.log, rev), nil
}

// ChangesSince returns the change from revision rev to this snapshot,
// composed: O(T log E) for E entries of total size T, by composing them
// pairwise.
func (s *Snapshot) ChangesSince(rev Rev) (change.Set, error) {
	if rev > s.rev {
		return change.Set{}, fmt.Errorf("%w: %d, snapshot at %d", ErrRev, rev, s.rev)
	}
	return composeEntries(s.log, rev, s.rev, s.lenAt(rev)), nil
}

// Net returns the change from revision from to revision to (from <= to
// <= Rev()), composed like ChangesSince and then trimmed as
// change.Set.Trim trims against the text at from: text that was changed
// and changed back, or rewritten with itself, does not count. It needs no
// copy of that text: the composed inverse carries what was deleted
// (change.Set.TrimWith). Cost: twice ChangesSince.
func (s *Snapshot) Net(from, to Rev) (change.Set, error) {
	if from > to || to > s.rev {
		return change.Set{}, fmt.Errorf("%w: [%d, %d], snapshot at %d", ErrRev, from, to, s.rev)
	}
	fwd := composeEntries(s.log, from, to, s.lenAt(from))
	return fwd.TrimWith(s.log.compose(int(from), int(to), true, fwd.LenAfter())), nil
}

// composeEntries composes the changes of the entries after from up to
// to, starting from a text of n bytes, using the log's cache of composed
// blocks.
func composeEntries(log entryLog, from, to Rev, n int) change.Set {
	return log.compose(int(from), int(to), false, n)
}

// Stamped is a position recorded at a revision, to be resolved at a later
// one. Positions from outside the buffer's thread (an agent's offset, an
// LSP diagnostic) travel as Stamped values.
type Stamped struct {
	Rev  Rev
	Off  int
	Bias rope.Bias
}

// Resolve maps p to this snapshot's revision, through each log entry in
// turn (never through their composition, which would move positions
// inside rewritten text differently). It reports an error if p is not a
// position of the text at p.Rev, or lands inside a UTF-8 sequence. Cost:
// O(E · k) for E entries of k replacements.
func (s *Snapshot) Resolve(p Stamped) (int, error) {
	if p.Rev > s.rev {
		return 0, fmt.Errorf("%w: %d, snapshot at %d", ErrRev, p.Rev, s.rev)
	}
	if p.Off < 0 || p.Off > s.lenAt(p.Rev) || p.Bias > rope.Right {
		return 0, fmt.Errorf("%w: %d at revision %d", ErrOffset, p.Off, p.Rev)
	}
	off := p.Off
	for i := int(p.Rev); i < int(s.rev); i++ {
		e := s.log.at(i)
		next, outside := e.Changes.MapPos(off, p.Bias, change.TrackDel)
		if !outside {
			// off is strictly inside a replacement: the text it deleted, which
			// the inverse carries, says whether off was a rune boundary.
			if !insideBoundary(e.Changes, e.Inverse, off) {
				return 0, fmt.Errorf("%w: %d is inside a UTF-8 sequence at revision %d", ErrOffset, p.Off, p.Rev)
			}
		}
		off = next
	}
	if err := checkOffsets(s.text, off); err != nil {
		return 0, err
	}
	return off, nil
}

// insideBoundary reports whether off, strictly inside a replacement of cs,
// is a rune boundary of the text that replacement deleted (the
// replacement's counterpart in inv carries it).
func insideBoundary(cs, inv change.Set, off int) bool {
	edits, deleted := cs.Edits(), inv.Edits()
	for k, r := range edits {
		if r.Start < off && off < r.End {
			return utf8.RuneStart(deleted[k].Text[off-r.Start])
		}
	}
	return true
}

// Marker returns the marker with id as it is in this snapshot: its stamp
// (the marker as added or last re-stamped, and the revision then) mapped
// through the log entries since, O(E) for E entries.
func (s *Snapshot) Marker(id marker.ID) (marker.Mark, bool) {
	rev, mk, ok := s.markers.Stamp(id)
	if !ok {
		return marker.Mark{}, false
	}
	return s.mapMark(mk, Rev(rev)), true
}

// QueryMarkers returns the markers of layer that meet the closed range
// [start, end] in this snapshot: those with Start <= end and End >= start,
// collapsed ones included, in order of Start (then ID). It answers as the
// old marker.Set.Query did, which kept per-layer trees moved on every edit.
// Here the first query of a layer in a snapshot moves that layer's markers
// to the snapshot in one sorted sweep through the entries since their
// stamps (marker.Set.Layer: about O(m log m) plus O(k log² m) per entry
// of k replacements, under a millisecond for 3 000 markers 1 023 entries
// behind) and keeps them with the snapshot; later queries of the layer in
// that snapshot (the other carets of one command) scan the kept list,
// O(m) with no mapping.
func (s *Snapshot) QueryMarkers(layer marker.Layer, start, end int) iter.Seq[marker.Mark] {
	return func(yield func(marker.Mark) bool) {
		if end < start {
			return
		}
		for _, mk := range s.layerMarks(layer) {
			if mk.Start > end {
				return
			}
			if mk.End >= start && !yield(mk) {
				return
			}
		}
	}
}

// markerQueries keeps, per layer, the markers moved to one snapshot.
type markerQueries struct {
	mu      sync.Mutex
	byLayer map[marker.Layer][]marker.Mark
}

// layerMarks returns layer's markers at s, sorted by Start then ID.
func (s *Snapshot) layerMarks(layer marker.Layer) []marker.Mark {
	q := s.queries
	if q != nil {
		q.mu.Lock()
		ms, ok := q.byLayer[layer]
		q.mu.Unlock()
		if ok {
			return ms
		}
	}
	ms := s.markers.LayerAt(layer, uint64(s.rev), func(i uint64) marker.Step { return s.log.at(int(i)).Step() })
	if q != nil {
		q.mu.Lock()
		if q.byLayer == nil {
			q.byLayer = map[marker.Layer][]marker.Mark{}
		}
		q.byLayer[layer] = ms
		q.mu.Unlock()
	}
	return ms
}

// mapMark maps mk, a marker at revision from, through the log entries
// since, one by one (marker.Mark.Through: what an undo, redo or move put
// back brings a comment back).
func (s *Snapshot) mapMark(mk marker.Mark, from Rev) marker.Mark {
	for i := int(from); i < int(s.rev); i++ {
		mk = mk.Through(s.log.at(i).Step())
	}
	return mk.Plain() // its ghosts stay in the stamps
}

// textOf returns bytes [start, end) of r as a string.
func textOf(r rope.Rope, start, end int) string {
	var b strings.Builder
	b.Grow(end - start)
	for c := range r.Chunks(start, end) {
		b.WriteString(c)
	}
	return b.String()
}
