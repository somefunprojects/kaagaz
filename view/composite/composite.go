// Package composite holds the part of a composite document (note 12) that
// is about buffers and nothing else: an Excerpt, the lines of a real buffer
// one item of the document shows, and the stable IDs of its nodes. It knows
// nothing of reviews and does not import the view.
//
// # Excerpt bounds (note 12, Revision R1)
//
// An excerpt has no window marker. It is its focus markers (the bytes the
// item is about; layer "composite.focus", NeverGrows, Collapse) plus two
// integers: the context lines shown above the first focus and below the
// last. The shown lines are derived at every revision (Lines), so an edit
// by anyone moves them with the text, and no edit by anyone but the reader
// can make the window larger than its focus plus its context: an agent that
// replaces 190,000 lines in one edit collapses the focus, it does not pull
// the replacement in.
//
// Only the reader's own edit changes the counts (OwnEdit): it keeps the
// window's first line and moves its last by the lines the edit added.
package composite

import (
	"errors"
	"sync"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// FocusLayer is the marker layer of focus ranges.
var FocusLayer = func() marker.Layer {
	l, err := marker.NewLayer("composite.focus")
	if err != nil {
		panic(err)
	}
	return l
}()

// DefaultContext is the number of context lines on each side of a focus.
const DefaultContext = 3

// Excerpt is a window of lines on a buffer.
type Excerpt struct {
	Buf *buffer.Buffer

	mu            sync.Mutex
	focus         []marker.ID
	before, after int
	released      bool
	// zoomed: the counts are Whole on both sides (Zoom), and saved holds
	// the counts to go back to
	zoomed bool
	saved  [2]int
}

// Whole is a context count larger than any text's line count: an excerpt
// zoomed to its whole file (Zoom) has it on both sides, so the file stays
// whole whatever is added to it.
const Whole = 1 << 40

// ErrMoved reports that the buffer's head moved while markers were being
// placed, more often than a retry could follow.
var ErrMoved = errors.New("composite: the buffer kept changing while the excerpt was bound")

// NewExcerpt binds an excerpt to buf. ranges are the focus ranges, byte
// offsets of the snapshot at; they are carried to the head through the
// edits since. before and after are the context line counts.
func NewExcerpt(buf *buffer.Buffer, at *buffer.Snapshot, ranges [][2]int, before, after int) (*Excerpt, error) {
	x := &Excerpt{Buf: buf, before: max(0, before), after: max(0, after)}
	for _, r := range ranges {
		id, err := addFocus(buf, at.Rev(), r)
		if err != nil {
			x.Release()
			return nil, err
		}
		x.focus = append(x.focus, id)
	}
	if len(x.focus) == 0 {
		return nil, errors.New("composite: an excerpt needs a focus")
	}
	return x, nil
}

// addFocus places one focus marker. The marker has to be added at the
// head, which another writer may have moved since rev: the range is
// resolved to the head, added, and the add checked to have happened at the
// revision it was resolved for (the scroll anchor's rule, view/editor.go).
func addFocus(buf *buffer.Buffer, rev buffer.Rev, r [2]int) (marker.ID, error) {
	for try := 0; try < 8; try++ {
		head := buf.Snapshot()
		a, err := head.Resolve(buffer.Stamped{Rev: rev, Off: r[0], Bias: rope.Right})
		if err != nil {
			return 0, err
		}
		b, err := head.Resolve(buffer.Stamped{Rev: rev, Off: r[1], Bias: rope.Left})
		if err != nil {
			return 0, err
		}
		b = max(a, b)
		mk, err := buf.AddMarker(marker.Spec{Start: a, End: b, Layer: FocusLayer, Stick: marker.NeverGrows, OnDelete: marker.Collapse})
		if err != nil {
			continue // the head moved and shrank under the range
		}
		if at, _, ok := buf.Snapshot().Markers().Stamp(mk.ID); ok && buffer.Rev(at) == head.Rev() {
			return mk.ID, nil
		}
		buf.RemoveMarker(mk.ID)
	}
	return 0, ErrMoved
}

// Release removes the excerpt's markers from the buffer.
func (x *Excerpt) Release() {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.released {
		return
	}
	x.released = true
	for _, id := range x.focus {
		x.Buf.RemoveMarker(id)
	}
}

// Focus is one focus range in a snapshot.
type Focus struct {
	Start, End int
	// Deleted: every byte of the focus was deleted and it held some.
	Deleted bool
}

// Focuses returns the focus ranges in snap, in the excerpt's order. ok is
// false if snap does not hold the markers (it is older than the excerpt,
// or the excerpt was released).
func (x *Excerpt) Focuses(snap *buffer.Snapshot) (out []Focus, ok bool) {
	x.mu.Lock()
	ids := x.focus
	rel := x.released
	x.mu.Unlock()
	if rel {
		return nil, false
	}
	out = make([]Focus, 0, len(ids))
	for _, id := range ids {
		mk, ok := snap.Marker(id)
		if !ok {
			return nil, false
		}
		out = append(out, Focus{Start: mk.Start, End: mk.End, Deleted: mk.Deleted})
	}
	return out, true
}

// Released reports whether the excerpt's markers were removed (Release).
func (x *Excerpt) Released() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.released
}

// Span is the lines focuses fs (non-empty, of one snapshot whose text is
// text) themselves cover: Lines without the context.
func Span(text rope.Rope, fs []Focus) (first, last int) { return span(text, fs) }

// Context returns the context line counts.
func (x *Excerpt) Context() (before, after int) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.before, x.after
}

// SetContext sets the painted context line counts directly (clamped >= 0),
// leaving zoomed excerpts untouched.
func (x *Excerpt) SetContext(before, after int) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.zoomed {
		return
	}
	x.before = max(0, before)
	x.after = max(0, after)
}

// span is the lines the focuses themselves cover in text: from the line of
// the first focus start to the line of the last focus's last byte.
func span(text rope.Rope, fs []Focus) (first, last int) {
	lo, hi := fs[0].Start, fs[0].End
	hiEmpty := fs[0].Start == fs[0].End
	for _, f := range fs[1:] {
		if f.Start < lo {
			lo = f.Start
		}
		if f.End > hi || (f.End == hi && f.Start == f.End) {
			hi, hiEmpty = f.End, f.Start == f.End
		}
	}
	first = text.OffsetToPoint(lo).Line
	end := hi
	if !hiEmpty && end > lo {
		end-- // the last byte of a focus that ends with its line's terminator
	}
	last = max(first, text.OffsetToPoint(end).Line)
	return first, last
}

// Lines returns the lines the excerpt shows in snap, inclusive: the line
// rule. It is a function of the snapshot and the two counts only.
func (x *Excerpt) Lines(snap *buffer.Snapshot) (first, last int, ok bool) {
	fs, ok := x.Focuses(snap)
	if !ok {
		return 0, 0, false
	}
	text := snap.Text()
	f, l := span(text, fs)
	before, after := x.Context()
	return max(0, f-before), min(max(0, text.LineCount()-1), l+after), true
}

// OwnEdit records the reader's own edit: in snap, the snapshot after it,
// the excerpt is to show the lines first..last. The context counts follow.
func (x *Excerpt) OwnEdit(snap *buffer.Snapshot, first, last int) {
	fs, ok := x.Focuses(snap)
	if !ok {
		return
	}
	text := snap.Text()
	f, l := span(text, fs)
	b, a := max(0, f-first), max(0, last-l)
	x.mu.Lock()
	// A window that reaches the start (end) of the text shows fewer lines
	// than its count asks for there; that count is kept, not cut to the
	// lines shown: the reader's edit did not ask for fewer.
	if first == 0 {
		b = max(b, x.before)
	}
	if last >= text.LineCount()-1 {
		a = max(a, x.after)
	}
	x.before, x.after = b, a
	x.mu.Unlock()
}

// Grow is the reader's asking for more (or, negative, fewer) lines around
// the excerpt: above lines more above the first focus and below lines more
// under the last, in snap (the head, as the reader sees it). A side a count
// is not asked for keeps its count. A count never goes below zero nor past
// the text's edge (a count beyond the first line asks for nothing more, so
// that a shrink after it shows at once). Only the counts change: no marker
// moves, so no text is bound differently. It reports whether a count
// changed. Growing a zoomed excerpt ends the zoom (Zoom then saves anew).
func (x *Excerpt) Grow(snap *buffer.Snapshot, above, below int) bool {
	fs, ok := x.Focuses(snap)
	if !ok {
		return false
	}
	text := snap.Text()
	f, l := span(text, fs)
	room := max(0, text.LineCount()-1-l)
	x.mu.Lock()
	defer x.mu.Unlock()
	b0, a0 := x.before, x.after
	if above != 0 {
		x.before = max(0, min(min(x.before, f)+above, f))
	}
	if below != 0 {
		x.after = max(0, min(min(x.after, room)+below, room))
	}
	changed := x.before != b0 || x.after != a0
	if changed {
		x.zoomed = false
	}
	return changed
}

// Zoom turns the excerpt into its whole file, or, zoomed, back into the
// counts it had (one level, note 06 §7.2). It reports whether it is zoomed
// now. While zoomed the reader's own edits keep it whole (OwnEdit keeps a
// count at the text's edge).
func (x *Excerpt) Zoom() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.zoomed {
		x.before, x.after = x.saved[0], x.saved[1]
		x.zoomed = false
		return false
	}
	x.saved = [2]int{x.before, x.after}
	x.before, x.after, x.zoomed = Whole, Whole, true
	return true
}

// Zoomed reports whether the excerpt shows its whole file by Zoom.
func (x *Excerpt) Zoomed() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.zoomed
}

// IDs gives nodes stable identities: a key seen before keeps its ID (note
// 12, I1). Keys are full-length strings, never hash prefixes (R22.4).
type IDs struct {
	mu   sync.Mutex
	ids  map[string]uint64
	next uint64
}

// ID returns the identity of key.
func (d *IDs) ID(key string) uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ids == nil {
		d.ids = map[string]uint64{}
	}
	if id, ok := d.ids[key]; ok {
		return id
	}
	d.next++
	d.ids[key] = d.next
	return d.next
}
