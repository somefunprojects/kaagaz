// Package change implements change sets: a batch of simultaneous
// replacements to a text, with the algebra an editor needs for undo,
// history and concurrent edits (after CodeMirror's ChangeSet, in byte
// offsets and as a list of replacements rather than sections).
//
// # Semantics
//
// A Set holds replacements sorted by position. Each one deletes the bytes
// [Start, End) of the original text and inserts Text in their place. All
// positions refer to the text before the change.
//
// A replacement is treated as one region, the closed interval [Start,
// End]: a position anywhere in it, including either end, collapses to the
// point where Text goes, and lands before Text with Left bias or after it
// with Right bias. Replacements that touch (one's End is the next one's
// Start) form one region, so New merges them. Hence the canonical form is
// unique: sets with the same effect on every text and every position are
// equal.
//
// Sets know lengths, not text: offsets are bytes, and it is up to the
// caller to keep them on rune boundaries (rope.Rope.Replace panics
// otherwise).
package change

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/rope"
)

// Replace replaces bytes [Start, End) of a text with Text.
type Replace struct {
	Start, End int
	Text       string
}

func (r Replace) isNoop() bool { return r.Start == r.End && r.Text == "" }

// Set is a canonical change set. Its replacements are sorted, separated by
// at least one unchanged byte, and none is a no-op. The zero value is the
// empty change to the empty text.
type Set struct {
	lenBefore, lenAfter int
	edits               []Replace
}

var (
	// ErrRange reports a replacement outside [0, lenBefore] or with
	// End < Start.
	ErrRange = errors.New("change: replacement out of range")
	// ErrOverlap reports two replacements that delete a common byte, or an
	// insertion strictly inside another replacement's deleted range.
	ErrOverlap = errors.New("change: overlapping replacements")
	// ErrInvalidText reports inserted text that is not valid UTF-8.
	ErrInvalidText = errors.New("change: inserted text is not valid UTF-8")
	// ErrMismatch reports a set checked against a document of another
	// length, or with an offset inside one of the document's UTF-8
	// sequences.
	ErrMismatch = errors.New("change: set does not fit the document")
)

// New returns the canonical set of the given replacements to a text of
// lenBefore bytes. Inserted text must be valid UTF-8; whether the offsets
// fall on rune boundaries depends on the document, which Check verifies. The replacements may come in any order; they must not
// overlap, but may touch. Touching replacements are merged in position
// order; for several at the same point (insertions at one offset, or
// insertions at the start of a replacement) insertions come first and
// otherwise the order of the arguments is kept. No-op replacements (empty
// range, empty text) are ignored.
func New(lenBefore int, edits ...Replace) (Set, error) {
	if lenBefore < 0 {
		return Set{}, fmt.Errorf("%w: negative length %d", ErrRange, lenBefore)
	}
	sorted := make([]Replace, 0, len(edits))
	for _, e := range edits {
		if e.Start < 0 || e.Start > e.End || e.End > lenBefore {
			return Set{}, fmt.Errorf("%w: [%d, %d) in text of %d bytes", ErrRange, e.Start, e.End, lenBefore)
		}
		if !utf8.ValidString(e.Text) {
			return Set{}, fmt.Errorf("%w: %q", ErrInvalidText, e.Text)
		}
		if !e.isNoop() {
			sorted = append(sorted, e)
		}
	}
	slices.SortStableFunc(sorted, func(a, b Replace) int {
		return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(a.End, b.End))
	})
	var b builder
	for i, e := range sorted {
		if i > 0 && e.Start < sorted[i-1].End {
			return Set{}, fmt.Errorf("%w: [%d, %d) and [%d, %d)", ErrOverlap,
				sorted[i-1].Start, sorted[i-1].End, e.Start, e.End)
		}
		b.add(e)
	}
	return b.set(lenBefore), nil
}

// builder accumulates replacements in position order, merging touching
// ones and dropping no-ops, so that what it builds is canonical.
type builder struct {
	edits []Replace
	text  strings.Builder // pending text of the last edit while it grows
	open  bool            // the last edit's text is in text
}

func (b *builder) add(e Replace) {
	if e.isNoop() {
		return
	}
	if n := len(b.edits); n > 0 && b.edits[n-1].End == e.Start {
		last := &b.edits[n-1]
		if !b.open {
			b.text.Reset()
			b.text.WriteString(last.Text)
			b.open = true
		}
		b.text.WriteString(e.Text)
		last.End = e.End
		return
	}
	b.flush()
	b.edits = append(b.edits, e)
}

func (b *builder) flush() {
	if b.open {
		b.edits[len(b.edits)-1].Text = b.text.String()
		b.text = strings.Builder{}
		b.open = false
	}
}

func (b *builder) set(lenBefore int) Set {
	b.flush()
	s := Set{lenBefore: lenBefore, lenAfter: lenBefore, edits: b.edits}
	for _, e := range s.edits {
		s.lenAfter += len(e.Text) - (e.End - e.Start)
	}
	return s
}

// LenBefore returns the length of the text the set applies to.
func (s Set) LenBefore() int { return s.lenBefore }

// LenAfter returns the length of the text the set produces.
func (s Set) LenAfter() int { return s.lenAfter }

// IsEmpty reports whether the set changes nothing.
func (s Set) IsEmpty() bool { return len(s.edits) == 0 }

// Edits returns a copy of the replacements, in canonical order.
func (s Set) Edits() []Replace { return slices.Clone(s.edits) }

// String formats the set compactly, for debugging.
func (s Set) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d→%d", s.lenBefore, s.lenAfter)
	for _, e := range s.edits {
		fmt.Fprintf(&b, " [%d,%d)%q", e.Start, e.End, e.Text)
	}
	return b.String()
}

// Check reports whether the set can be applied to doc: doc must be
// LenBefore() bytes long and every offset must fall on a rune boundary of
// doc. A set built by New from untrusted input (an agent's patch) should be
// checked before Apply, which panics on a set that does not fit. Sets
// derived from checked sets by Compose, Map and Apply's inverse fit their
// documents by construction. Cost: O(k log n) for k replacements.
func (s Set) Check(doc rope.Rope) error {
	if doc.Len() != s.lenBefore {
		return fmt.Errorf("%w: set for %d bytes, document of %d", ErrMismatch, s.lenBefore, doc.Len())
	}
	if len(s.edits) >= wholeEdits {
		return s.checkWhole(doc)
	}
	for _, e := range s.edits {
		for _, off := range []int{e.Start, e.End} {
			if b, ok := doc.Cursor(off).NextByte(); ok && !utf8.RuneStart(b) {
				return fmt.Errorf("%w: offset %d is inside a UTF-8 sequence", ErrMismatch, off)
			}
		}
	}
	return nil
}

// Apply applies the set to r, which must be LenBefore() bytes long, and
// returns the result and the inverse set: the change from the result back
// to r, which carries the deleted text so that undoing needs no copy of
// the old document. It panics unless s.Check(r) succeeds. Cost:
// O(k log n + changed bytes) for k replacements.
func (s Set) Apply(r rope.Rope) (rope.Rope, Set) {
	if r.Len() != s.lenBefore {
		panic(fmt.Sprintf("change: applying a set for %d bytes to a text of %d", s.lenBefore, r.Len()))
	}
	inv := Set{lenBefore: s.lenAfter, lenAfter: s.lenBefore, edits: make([]Replace, len(s.edits))}
	if len(s.edits) >= wholeEdits {
		return s.applyWhole(r, inv), inv
	}
	delta := 0
	for i, e := range s.edits {
		var deleted strings.Builder
		deleted.Grow(e.End - e.Start)
		for c := range r.Chunks(e.Start, e.End) {
			deleted.WriteString(c)
		}
		start := e.Start + delta
		inv.edits[i] = Replace{start, start + len(e.Text), deleted.String()}
		delta += len(e.Text) - (e.End - e.Start)
	}
	// Back to front, so that earlier offsets stay valid.
	ed := rope.NewEditor(r)
	for _, e := range slices.Backward(s.edits) {
		ed.Replace(e.Start, e.End, e.Text)
	}
	return ed.Rope(), inv
}

// wholeEdits is the number of edits from which Apply builds the new text
// in one pass instead of splicing each edit into the rope (a replace all of
// 200,000 matches: one pass of 10 MB is some tens of milliseconds, the
// splices seconds).
const wholeEdits = 4096

// checkWhole is Check's rune boundaries in one pass over the text (the
// offsets are sorted).
func (s Set) checkWhole(doc rope.Rope) error {
	k, at := 0, 0 // the next offset is s.edits[k/2].Start or .End
	off := func() int {
		if k%2 == 0 {
			return s.edits[k/2].Start
		}
		return s.edits[k/2].End
	}
	for c := range doc.Chunks(0, doc.Len()) {
		for k < 2*len(s.edits) && off() < at+len(c) {
			if o := off(); !utf8.RuneStart(c[o-at]) {
				return fmt.Errorf("%w: offset %d is inside a UTF-8 sequence", ErrMismatch, o)
			}
			k++
		}
		at += len(c)
	}
	return nil
}

// applyWhole is Apply in one pass over the text: inv's edits are filled.
func (s Set) applyWhole(r rope.Rope, inv Set) rope.Rope {
	old := r.String()
	var b strings.Builder
	b.Grow(s.lenAfter)
	at, delta := 0, 0
	for i, e := range s.edits {
		b.WriteString(old[at:e.Start])
		b.WriteString(e.Text)
		at = e.End
		start := e.Start + delta
		inv.edits[i] = Replace{start, start + len(e.Text), strings.Clone(old[e.Start:e.End])} // a copy: the inverse must not keep the old text alive
		delta += len(e.Text) - (e.End - e.Start)
	}
	b.WriteString(old[at:])
	return rope.FromString(b.String())
}

// Trim returns an equivalent change to doc without the parts of each
// replacement that rewrite text with itself: the common prefix and suffix
// of the deleted and inserted text (cut at rune boundaries), and whole
// replacements that change nothing. This is what a diff would produce and
// what conflict detection should see. Positions inside the trimmed parts
// no longer collapse under MapPos.
func (s Set) Trim(doc rope.Rope) Set {
	if doc.Len() != s.lenBefore {
		panic(fmt.Sprintf("change: trimming a set for %d bytes against a text of %d", s.lenBefore, doc.Len()))
	}
	var b builder
	whole := ""
	if len(s.edits) >= wholeEdits { // one copy, not a seek per edit
		whole = doc.String()
	}
	for _, e := range s.edits {
		var del string
		if len(s.edits) >= wholeEdits {
			del = whole[e.Start:e.End] // compared only: nothing keeps it
		} else {
			var old strings.Builder
			for c := range doc.Chunks(e.Start, e.End) {
				old.WriteString(c)
			}
			del = old.String()
		}
		ins := e.Text
		p := commonPrefix(del, ins)
		q := commonSuffix(del[p:], ins[p:])
		b.add(Replace{e.Start + p, e.End - q, ins[p : len(ins)-q]})
	}
	return b.set(s.lenBefore)
}

// TrimWith is Trim without the document: it takes the text each
// replacement deletes from inv, which must be s's inverse (as Apply returns
// it, or the composition of the inverses of a sequence whose composition
// is s). The two sets' replacements then correspond one to one: s's are
// separated by unchanged bytes, which separate inv's too. TrimWith panics
// if inv is not an inverse of s, which is a caller bug.
func (s Set) TrimWith(inv Set) Set {
	if len(s.edits) != len(inv.edits) || inv.lenBefore != s.lenAfter || inv.lenAfter != s.lenBefore {
		panic(fmt.Sprintf("change: TrimWith: %v is not an inverse of %v", inv, s))
	}
	var b builder
	delta := 0
	for k, e := range s.edits {
		d := inv.edits[k]
		if d.Start != e.Start+delta || d.End != d.Start+len(e.Text) || len(d.Text) != e.End-e.Start {
			panic(fmt.Sprintf("change: TrimWith: %v is not an inverse of %v (replacement %d)", inv, s, k))
		}
		delta += len(e.Text) - (e.End - e.Start)
		p := commonPrefix(d.Text, e.Text)
		q := commonSuffix(d.Text[p:], e.Text[p:])
		b.add(Replace{e.Start + p, e.End - q, e.Text[p : len(e.Text)-q]})
	}
	return b.set(s.lenBefore)
}

// commonPrefix returns the length of the longest common prefix of a and b
// that ends on a rune boundary of both.
func commonPrefix(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	for n > 0 && (n < len(a) && !utf8.RuneStart(a[n]) || n < len(b) && !utf8.RuneStart(b[n])) {
		n--
	}
	return n
}

// commonSuffix returns the length of the longest common suffix of a and b
// that starts on a rune boundary of both.
func commonSuffix(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[len(a)-1-n] == b[len(b)-1-n] {
		n++
	}
	for n > 0 && !utf8.RuneStart(a[len(a)-n]) {
		n--
	}
	return n
}
