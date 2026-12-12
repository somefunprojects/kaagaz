// Package docview gives a review document as one flat text: every row's
// text (reviewdoc.RowLines), rows separated by a blank line, with the
// row and line each line of it comes from. No frame paints it (R69): it is
// the text `dt review text` prints and the review pane's probes read, and
// the line map that says where each item's title line is.
//
// Promises: Current is cheap when the document has not changed (one
// pointer comparison) and its result is immutable.
package docview

import (
	"strings"
	"sync"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// Source is the flat text of the current document of a review.
type Source struct {
	doc func() *reviewdoc.Doc

	mu   sync.Mutex
	snap *Snapshot
}

// NewFlat returns a source with a single item holding every row's text,
// rows separated by a blank line, of the document doc returns (for
// example Session.Doc). It flattens the document into one text, which the
// composite document must not do (notes/design/06-multibuffer.md), so
// nothing but the text should be built on it.
func NewFlat(doc func() *reviewdoc.Doc) *Source {
	return &Source{doc: doc}
}

// Entry is the one item of a snapshot.
type Entry struct {
	// Lines are the lines of the item's text, in order.
	Lines []LineRef
	// Text is the item's whole text.
	Text string
}

// LineRef is one line of an item's text.
type LineRef struct {
	// Start is the line's byte offset in the item's text.
	Start int
	// Row is the document row the line belongs to, and Line its line.
	// Row is nil for a separator line.
	Row  reviewdoc.Row
	Line reviewdoc.Line
}

// Snapshot is the immutable state of a Source for one document.
type Snapshot struct {
	doc     *reviewdoc.Doc
	entries []Entry
}

// Len is the number of items: always 1.
func (s *Snapshot) Len() int { return len(s.entries) }

// Doc returns the document the snapshot shows.
func (s *Snapshot) Doc() *reviewdoc.Doc { return s.doc }

// Entry returns item i with its lines.
func (s *Snapshot) Entry(i int) Entry { return s.entries[i] }

// Current returns the snapshot of the document doc returns now.
func (s *Source) Current() *Snapshot {
	d := s.doc()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.snap != nil && s.snap.doc == d {
		return s.snap
	}
	s.snap, _ = Flat(d, nil)
	return s.snap
}

// flatStopEvery is how many rows Flat makes between two asks of stop.
const flatStopEvery = 64

// Flat is the snapshot a Source's Current makes of d, made on the calling
// goroutine without a Source: the same text and lines, byte for byte. stop,
// if not nil, is asked every few rows; when it says true the work ends and
// Flat returns nil, false. d is immutable (Session.Doc), so any goroutine
// may call it.
func Flat(d *reviewdoc.Doc, stop func() bool) (*Snapshot, bool) {
	return flat(d, stop, reviewdoc.RowLines)
}

// FlatShortBinary is Flat with each binary side of an item in one line
// (reviewdoc.RowLinesShortBinary): the review text an agent reads.
func FlatShortBinary(d *reviewdoc.Doc, stop func() bool) (*Snapshot, bool) {
	return flat(d, stop, reviewdoc.RowLinesShortBinary)
}

func flat(d *reviewdoc.Doc, stop func() bool, rowLines func(reviewdoc.Row) []reviewdoc.Line) (*Snapshot, bool) {
	var rows []reviewdoc.Row
	if d != nil {
		rows = d.Rows
	}
	var b strings.Builder
	var refs []LineRef
	for i, row := range rows {
		if stop != nil && i%flatStopEvery == 0 && stop() {
			return nil, false
		}
		if i > 0 {
			refs = append(refs, LineRef{Start: b.Len()})
			b.WriteByte('\n')
		}
		for _, l := range rowLines(row) {
			refs = append(refs, LineRef{Start: b.Len(), Row: row, Line: l})
			b.WriteString(l.Text)
			b.WriteByte('\n')
		}
	}
	return &Snapshot{doc: d, entries: []Entry{{Lines: refs, Text: b.String()}}}, true
}
