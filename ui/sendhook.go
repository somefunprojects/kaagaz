package ui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// AtSend is R84's check as a batch goes out; it only reads. Each item goes
// as one reading of the Book, taken before the file is read, bears out
// against the file read then (DECISIONS, "an untouched file never goes as
// changed since"):
//   - the file confirms the place: as that reading says (current, moved,
//     changed), its Since against what was sealed;
//   - the file shows a change (it differs from the text the place was read
//     or saved in, is gone, is not text): changed since, as written;
//   - neither can be told (not attached and no saved place to compare, an
//     empty-quote place that is no longer an empty line's, an unreadable
//     file): unchecked, which claims nothing, Since kept.
//
// The Book moving between the outbox's read and this one (an attach, a
// close) never makes an item changed since.
func (s bookSink) AtSend(ctx context.Context, b comments.Batch) comments.Batch {
	ctx, cancel := context.WithTimeout(ctx, readWait)
	defer cancel()
	b.Items = slices.Clone(b.Items)
	for i := range b.Items {
		it, got := &b.Items[i], unknown
		if it.Base != nil || it.Status == comments.Orphaned || it.Since != nil && it.Since.Gone {
			continue // it claims no place in the file
		}
		s.w.shield("comments: AtSend", func() error { got = s.stands(ctx, it); return nil })
		switch got {
		case confirmed:
		case changed:
			it.Status, it.Now, it.NowText, it.NowTail, it.NowLen = comments.ChangedSince, comments.Lines{}, "", "", 0
		default:
			s.set(it, comments.Unchecked, comments.Lines{}, "", "", 0)
		}
	}
	return b
}

// verdict is what the file read at send says of an item's place.
type verdict int

const (
	unknown   verdict = iota // neither confirmed nor shown changed
	confirmed                // stands; the item was set to the reading
	changed                  // the file shows a change
)

// stands checks it against one reading of the Book (GetSnap, before the
// file) and the file read now; confirmed, it is set to that reading.
func (s bookSink) stands(ctx context.Context, it *comments.Item) verdict {
	v, snap, found := s.book().GetSnap(it.Comment) // before the file is read
	if !found {
		return unknown
	}
	data, id, err := s.w.cfg.Store.Read(ctx, s.w.storePath(it.Path))
	switch {
	case errors.Is(err, filestore.ErrNotRegular):
		return changed // a folder, FIFO or device in its place
	case err != nil:
		return unknown // unreadable: nothing to compare
	case !id.Exists:
		return changed // deleted or renamed
	}
	buf, err := buffer.Open(bytes.NewReader(data), buffer.Options{})
	if err != nil || buf.Snapshot().BadBytes() && snap != nil && !snap.BadBytes() {
		return changed // no longer text: the place was read from text, the file now is not
	}
	text := buf.Snapshot().Text().String()
	switch v.Status {
	case comments.Unchecked:
		return s.standsSaved(it, v, text)
	case comments.Current, comments.Moved, comments.Changed:
	case comments.Orphaned:
		return changed // the Book's reading has the place lost
	default:
		return unknown
	}
	if snap == nil {
		return unknown
	}
	t, cut := snap.Text(), snap.Text().Len()
	if v.Now.Last < t.LineCount() {
		cut = t.LineStart(v.Now.Last) // through the break of its last line
	}
	want := t.Slice(0, cut).String()
	if !strings.HasPrefix(text, want) || cut == t.Len() && text != want {
		return changed
	}
	now := t.Slice(v.Start, v.End).String()
	if v.Status == it.Status && v.Now == it.Now && (v.Status != comments.Changed || nowReads(it, now)) {
		return confirmed // the reading the batch was made from: as it is
	}
	nowText, nowTail, nowLen := "", "", 0
	if v.Status == comments.Changed {
		nowText, nowTail = s.book().CutQuote(now)
		nowLen = len(now)
	}
	s.set(it, v.Status, v.Now, nowText, nowTail, nowLen)
	return confirmed
}

// standsSaved checks a file not attached against the place saved for it:
// the whole file must be the text it was saved in, and the place must still
// read as the comment's (its quote, or an empty line for an empty quote).
func (s bookSink) standsSaved(it *comments.Item, v comments.View, text string) verdict {
	if v.Saved == nil || v.Saved.Orphaned {
		return unknown
	}
	sum := sha256.Sum256([]byte(text))
	if v.Saved.FileHash != hex.EncodeToString(sum[:]) {
		return changed // not the text the place was saved in
	}
	r := rope.FromString(text)
	a, err := comments.MakeAnchor(r, v.Saved.Start, v.Saved.End, 0)
	if err != nil {
		return unknown
	}
	switch {
	case v.Anchor.QuoteLen > 0 && a.QuoteHash == v.Anchor.QuoteHash:
	case v.Anchor.QuoteLen == 0 && v.Anchor.Line && emptyLineAt(r, v.Saved.Start, v.Saved.End):
	default:
		return unknown // the saved place does not read as the comment's
	}
	st := comments.Moved
	if a.Lines == v.Anchor.Lines {
		st = comments.Current
	}
	s.set(it, st, a.Lines, "", "", 0)
	return confirmed
}

// emptyLineAt reports a point at the start of an empty line.
func emptyLineAt(r rope.Rope, start, end int) bool {
	if start != end || start > r.Len() {
		return false
	}
	l := r.OffsetToPoint(start).Line
	return r.LineStart(l) == start && r.LineEnd(l) == start
}

// set gives it a new reading, keeping what was sealed in Since: the item as
// BatchNow made it, unless that already said what was sealed.
func (s bookSink) set(it *comments.Item, st comments.AnchorStatus, now comments.Lines, nowText, nowTail string, nowLen int) {
	if it.Since == nil && (st != it.Status || now != it.Now || nowText != it.NowText || nowTail != it.NowTail || nowLen != it.NowLen) {
		it.Since = &comments.AsSealed{Status: it.Status, Now: it.Now, Path: it.Path, NowBase: it.NowBase}
	}
	it.Status, it.Now, it.NowText, it.NowTail, it.NowLen = st, now, nowText, nowTail, nowLen
	if sl := it.Since; sl != nil && !sl.Gone && sl.Status == st && sl.Now == now && sl.Path == it.Path && sl.NowBase == it.NowBase && st != comments.Changed {
		it.Since = nil // back as it was sealed
	}
}

// nowReads reports whether a Changed item's text (its head and tail, cut
// as a quote) is now's.
func nowReads(it *comments.Item, now string) bool {
	return len(now) == it.NowLen && strings.HasPrefix(now, it.NowText) && strings.HasSuffix(now, it.NowTail) &&
		(it.NowTail != "" || now == it.NowText)
}
