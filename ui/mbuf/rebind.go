package mbuf

import (
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/view"
)

// Rebind (note 06 plan §1, step 7, amended after scoped review).
//
// In a live buffer nothing is ever placed again: a focus whose text is
// deleted only flags its item ("changed · was:", the quote kept), and the
// window stays at the collapse point. Placing a live Deleted focus could
// bind it to another copy of the quote, and the item would show other
// code under the old label.
//
// Only when an entry's excerpt is made again after it was let go (its
// file was closed and opened again, it was a read-only copy and turned
// live, or the consumer set its entries again from its source without
// it, then with it) are its spans found again, by the whole-line anchor
// each got when first bound (comments.MakeAnchor; comments.PlaceLines
// finds it, at whole lines only: a line "x = 1" is never found inside
// "max = 1"). A span is accepted only if its quote was unique in the file then
// and is unique now; otherwise the item is Gone, with the quote and why
// (comments' orphan reasons: text-deleted, quote-not-found,
// quote-ambiguous). Never a guess: a short line that appears twice is
// Gone, never the other copy.

// Anchor is the anchor of one span of an excerpt (a focus, whole lines),
// stamped when the excerpt was first bound.
type Anchor struct {
	comments.Anchor
	// Unique: the quote appeared once in the file's text then.
	Unique bool
}

// bound is what an entry's excerpt was first bound to: kept by entry key
// while the multibuffer lives, so that an excerpt made again finds the
// same text (rebind), not the same line numbers.
type bound struct {
	path    string
	ranges  []Lines
	anchors []Anchor
	quote   []string // per span: its first line, as "changed · was:" says it
	// deleted: a focus's text was deleted when its live excerpt was let
	// go (the item said "changed · was:"); a quote then not found is
	// text-deleted.
	deleted bool
	// gone: why the last rebind failed ("" if it did not), and the
	// document and Set it failed in. A Gone item tries again only when its
	// file was let go and read again, or at the consumer's next Set: never
	// at a rebuild of the same entries on the same buffer, where an edit
	// that made a copy unique would bind it to that copy.
	gone      comments.OrphanReason
	goneQuote string
	goneDoc   *view.Document
	goneSet   int
}

// stamp makes the anchors of spans rs of f's text: whole lines each.
func stamp(f *File, rs [][2]int, ranges []Lines) *bound {
	text := f.Now.Text()
	rec := &bound{ranges: slices.Clone(ranges)}
	for _, r := range rs {
		a, b := wholeLines(f, r)
		an, err := comments.MakeAnchor(text, a, b, 0)
		if err != nil { // cannot happen for line starts; then never rebound
			an = comments.Anchor{}
		}
		rec.anchors = append(rec.anchors, Anchor{Anchor: an, Unique: err == nil && unique(f.nowText(), an)})
		rec.quote = append(rec.quote, quoteOf(f.Now, r))
	}
	return rec
}

// wholeLines is range r of f's text widened to whole lines: from the start
// of its first line to the start of the line after its last (or the end).
func wholeLines(f *File, r [2]int) (int, int) {
	text := f.Now.Text()
	first := text.OffsetToPoint(r[0]).Line
	last := text.OffsetToPoint(max(r[0], r[1]-1)).Line
	a := text.LineStart(first)
	b := text.Len()
	if last+1 < text.LineCount() {
		b = text.LineStart(last + 1)
	}
	return a, b
}

// unique reports whether a's quote appears exactly once in text as whole
// lines (PlaceLines with no Prefix or Suffix to choose by).
func unique(text string, a comments.Anchor) bool {
	a.Prefix, a.Suffix = "", ""
	_, _, _, ok := comments.PlaceLines(text, a)
	return ok
}

// rebind finds rec's spans in text, the buffer's text now: the one place
// a Deleted, let-go or copied excerpt is placed again (Deleted -> Place ->
// Gone). It returns the spans, or why not and the quote of the span that
// failed.
func rebind(rec *bound, text string) (rs [][2]int, why comments.OrphanReason, quote string) {
	for k, a := range rec.anchors {
		s, e, reason, ok := comments.PlaceLines(text, a.Anchor)
		if ok && !(a.Unique && unique(text, a.Anchor)) {
			ok, reason = false, comments.ReasonQuoteAmbiguous
		}
		if !ok {
			if reason == comments.ReasonQuoteNotFound && rec.deleted {
				reason = comments.ReasonTextDeleted
			}
			if reason == comments.ReasonNone {
				reason = comments.ReasonQuoteNotFound
			}
			return nil, reason, rec.quote[k]
		}
		rs = append(rs, [2]int{s, e})
	}
	return rs, comments.ReasonNone, ""
}

// boundOf is the record of entry key's first bind, if c is still what was
// bound (same file and ranges); else, if c brings anchors from its source
// (Code.Anchors, one per range), a record made of them; else nil (bind by
// line numbers and stamp).
func (m *MB) boundOf(key string, c *Code) *bound {
	if rec := m.bound[key]; rec != nil && rec.path == c.Path && slices.Equal(rec.ranges, c.Ranges) {
		return rec
	}
	if len(c.Anchors) == 0 || len(c.Anchors) != len(c.Ranges) {
		return nil
	}
	rec := &bound{path: c.Path, ranges: slices.Clone(c.Ranges), anchors: slices.Clone(c.Anchors)}
	for _, a := range c.Anchors {
		rec.quote = append(rec.quote, quoteOfAnchor(a.Anchor))
	}
	m.bound[key] = rec
	return rec
}

// quoteOfAnchor is the first line of a's quote, cut to a row.
func quoteOfAnchor(a comments.Anchor) string {
	line, _, _ := strings.Cut(a.Quote, "\n")
	return cutRow(line)
}

// letGo releases lv, the live excerpt of entry key, and notes in its
// record whether a focus's text was deleted then. A live excerpt followed
// its text through every edit while it was live: let go with that text
// there, it is anchored again at it (the lines it showed last, unsaved and
// the person's edits included), so that made live again (the cap moved, a
// copy seen) it finds what it showed, not what it was first bound to. A
// deleted focus keeps the anchors it had: it is found again only if that
// text comes back.
func (m *MB) letGo(key string, lv *live) {
	if rec := m.bound[key]; rec != nil {
		snap := lv.Doc.Buf.Snapshot()
		why, _ := lv.deleted(snap)
		rec.deleted = why != ""
		if fs, ok := lv.X.Focuses(snap); ok && !rec.deleted && len(fs) == len(rec.anchors) {
			rs := make([][2]int, len(fs))
			for k, f := range fs {
				rs[k] = [2]int{f.Start, f.End}
			}
			now := stamp(&File{Now: snap}, rs, rec.ranges)
			rec.anchors, rec.quote = now.anchors, now.quote
		}
	}
	lv.X.Release()
	delete(m.lives, key)
}

// Anchors returns the anchors entry key's excerpt was bound by (first, or
// when it was last let go: letGo), one per range, for a consumer to keep with its source (a saved search or
// tour) and hand back in Code.Anchors when it loads it again.
func (m *MB) Anchors(key string) []Anchor {
	if rec := m.bound[key]; rec != nil {
		return slices.Clone(rec.anchors)
	}
	return nil
}
