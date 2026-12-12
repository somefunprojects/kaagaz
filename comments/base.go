package comments

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/rope"
)

// Comments on the base side of a review: on lines a change removed. The
// base version of a file never changes, so such a comment has no marker and
// is never Changed. Where it is, is decided by the same rule as for a file's
// text (place, the package documentation's rule 4) against the base text the
// review shows now for its path (AttachBase):
//
//	not attached                          Unchecked
//	same base file (hash) as commented    Current, at the commented range
//	another base file                     the quote's only exact occurrence
//	                                      (prefix and suffix break ties):
//	                                      Current or Moved
//	otherwise                             Orphaned: quote-not-found or
//	                                      quote-ambiguous
//
// Being in the base is all that is checked: whether the lines are still
// removed by the change under review is the review's to show.

// baseDoc is a base file attached by AttachBase.
type baseDoc struct {
	base       string
	text, hash string
	r          rope.Rope
	places     map[ID]placement
}

func copyBase(s *BaseSide) *BaseSide {
	if s == nil {
		return nil
	}
	c := *s
	return &c
}

// validBase checks the base side of a comment: a base and a label (what a
// prompt names the lines' version by: it is never empty), and the
// position in the base file it was made on.
func validBase(s *BaseSide, saved *SavedPos) bool {
	if s == nil {
		return true
	}
	return s.Base != "" && s.Label != "" && saved != nil && saved.FileHash != "" && !saved.Orphaned &&
		0 <= saved.Start && saved.Start <= saved.End
}

// AddBase makes an open comment on removed lines: sel is a range of the base
// version of the file at path (the base path), as the review showed it. The
// quote, its context and its lines are of sel.Text. The comment is not
// attached to anything: its status is Unchecked until AttachBase gives the
// base the review shows for path.
func (b *Book) AddBase(file string, sel BaseSelection, body string, author Author) (View, error) {
	file, err := cleanPath(file)
	if err != nil {
		return View{}, err
	}
	if err := b.checkText(body); err != nil {
		return View{}, err
	}
	if author != Human && author != Agent {
		return View{}, fmt.Errorf("comments: unknown author %q", author)
	}
	if sel.Base == "" || sel.Label == "" {
		return View{}, fmt.Errorf("%w: no base named, or no label for it", ErrInvalid)
	}
	if !utf8.ValidString(sel.Base) || !utf8.ValidString(sel.Label) || !utf8.ValidString(sel.Text) {
		return View{}, ErrUTF8
	}
	t := sel.Text
	if sel.Start < 0 || sel.Start > sel.End || sel.End > len(t) || !onBoundary(t, sel.Start) || !onBoundary(t, sel.End) {
		return View{}, ErrRange
	}
	if sel.Quote != "" && t[sel.Start:sel.End] != sel.Quote {
		return View{}, ErrQuote
	}
	anchor := makeAnchor(rope.FromString(t), sel.Start, sel.End, b.opts.MaxQuote)
	anchor.Lines = baseLinesOf(t, sel.Start, sel.End)
	pos := SavedPos{FileHash: hashString(t), Start: sel.Start, End: sel.End}
	side := &BaseSide{Base: sel.Base, Label: sel.Label}
	b.mu.Lock()
	defer b.mu.Unlock()
	raw, err := b.newID("c_", func(s string) bool { return b.comments[ID(s)] != nil })
	if err != nil {
		return View{}, err
	}
	id := ID(raw)
	if err := b.commit(&record{Ev: evCreated, ID: id, Path: file, Body: body, Author: author,
		Anchor: &anchor, Pos: &pos, BaseSide: side}); err != nil {
		return View{}, err
	}
	if d := b.bases[file]; d != nil {
		d.places[id] = place(d.text, d.hash, b.comments[id])
	}
	return b.view(b.comments[id]), nil
}

// AttachBase gives the base version of the file at path that the review
// shows now: base names it (reviewdoc.Scope), text is its bytes. The path's
// comments on removed lines are placed in it (see the rule above); it
// replaces a base attached before for path. It writes nothing to the
// journal.
func (b *Book) AttachBase(file, base, text string) (AttachReport, error) {
	file, err := cleanPath(file)
	if err != nil {
		return AttachReport{}, err
	}
	if !utf8.ValidString(text) {
		return AttachReport{}, ErrUTF8
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	d := &baseDoc{base: base, text: text, hash: hashString(text), r: rope.FromString(text), places: map[ID]placement{}}
	var rep AttachReport
	for _, id := range b.order {
		c := b.comments[id]
		if c.Path != file || c.Base == nil {
			continue
		}
		pl := place(d.text, d.hash, c)
		d.places[id] = pl
		if pl.ok {
			rep.Placed = append(rep.Placed, id)
		} else {
			rep.Orphaned = append(rep.Orphaned, id)
		}
	}
	b.bases[file] = d
	return rep, nil
}

// DetachBase forgets the base attached for path: its comments on removed
// lines are Unchecked again.
func (b *Book) DetachBase(file string) error {
	file, err := cleanPath(file)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.bases[file] == nil {
		return ErrNotAttached
	}
	delete(b.bases, file)
	return nil
}

// ListBase returns every comment on removed lines in creation order, or
// those of one base path if file is not empty. Their Start and End are
// offsets in the attached base text, and Rev is 0.
func (b *Book) ListBase(file string) []View {
	if file != "" {
		file, _ = cleanPath(file)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []View
	for _, id := range b.order {
		if c := b.comments[id]; c.Base != nil && (file == "" || c.Path == file) {
			out = append(out, b.view(c))
		}
	}
	return out
}

// baseView is viewSnap for a comment on removed lines. b.mu is held.
func (b *Book) baseView(c *Comment, v View) View {
	v.Base = copyBase(c.Base)
	d := b.bases[c.Path]
	if d == nil {
		return v
	}
	// Status, Start, End and Now are of the base attached, which may be
	// another base than the one commented on: say which.
	v.NowBase = d.base
	pl, ok := d.places[c.ID]
	if !ok {
		pl = place(d.text, d.hash, c)
		d.places[c.ID] = pl
	}
	if !pl.ok {
		v.Status, v.Reason = Orphaned, pl.reason
		return v
	}
	r := d.r
	v.Start, v.End = pl.start, pl.end
	v.Now = baseLinesOf(d.text, pl.start, pl.end)
	// place only returns a range whose text it checked against the quote,
	// or the commented range in the very text commented on.
	switch {
	case !holdsQuote(r, pl.start, pl.end, c.Anchor):
		// Not expected (a base comment has no Saved.Cur, and the saved
		// range is used only in the text it was made in), but a base text
		// is never Changed: what is not the quote is not found.
		v.Status, v.Reason, v.Start, v.End, v.Now = Orphaned, ReasonQuoteNotFound, 0, 0, Lines{}
	case v.Now != c.Anchor.Lines && !sameSaved(c.Saved, d.hash, pl.start, pl.end):
		// (the very range of the text commented on is never moved: an
		// anchor saved before ruling 3 counted its lines "\n" only)
		v.Status = Moved
	default:
		v.Status = Current
	}
	return v
}

func sameSaved(s *SavedPos, hash string, start, end int) bool {
	return s != nil && s.FileHash == hash && s.Start == start && s.End == end
}

// baseLinesOf is linesOf for a base text, counted as the review's diff
// counts its lines (ruling 3, 2026-12-07): "\n", "\r\n" and a lone "\r"
// each end one, so a comment on removed rows has the lines the review
// showed it on (reviewcomp BaseBlock.RowRange). A file's own text (linesOf)
// counts "\n" only, as the editor does: there a lone CR is content.
func baseLinesOf(t string, start, end int) Lines {
	first := diffLineEnds(t, start) + 1
	last := first
	if end > start {
		n := diffLineEnds(t, end)
		last = n + 1
		if c := t[end-1]; c == '\n' || c == '\r' && (end == len(t) || t[end] != '\n') {
			last = n // end is a line's start: the line before is the last
		}
		last = max(last, first)
	}
	return Lines{First: first, Last: last}
}

// diffLineEnds is the number of line endings in t[:off]: each "\n", and
// each "\r" not followed by "\n" in t.
func diffLineEnds(t string, off int) int {
	n := strings.Count(t[:off], "\n")
	for i := strings.IndexByte(t[:off], '\r'); i >= 0; {
		if i+1 >= len(t) || t[i+1] != '\n' {
			n++
		}
		j := strings.IndexByte(t[i+1:off], '\r')
		if j < 0 {
			break
		}
		i += j + 1
	}
	return n
}
