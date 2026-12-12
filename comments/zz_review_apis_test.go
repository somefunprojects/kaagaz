package comments

// Adversarial review of MakeAnchor/Place (commit ce8fcab). Each test states
// what the exported API should guarantee; a failure is a finding. No fixes.

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/rope"
)

// Place's doc says the returned range holds exactly the quote (or
// saved.Cur's text). But a caller that does not have the text's hash and
// passes "" (or a stale hash) with a SavedPos whose FileHash is "" (a
// zero-value or hand-built checkpoint) gets the saved offsets back
// unverified, in a text that does not hold the quote at all. The Book
// always computes textHash itself; an exported API takes the caller's word.
func TestZZReviewAPIsPlaceTrustsCallerHash(t *testing.T) {
	old := "alpha beta gamma\n"
	a, _ := MakeAnchor(rope.FromString(old), 6, 10, 0) // "beta"
	now := "something else entirely\n"

	// Empty hash with a hand-built SavedPos (FileHash left empty).
	st, en, _, ok := Place(now, a, &SavedPos{Start: 6, End: 10})
	if ok && now[st:en] != a.Quote {
		t.Errorf("empty textHash: Place returned %q at [%d,%d) as the anchor %q", now[st:en], st, en, a.Quote)
	}
	// Stale hash: the caller hands the old text's hash with the new text.
	oldHash := hashString(old)
	st, en, _, ok = Place(now, a, &SavedPos{FileHash: oldHash, Start: 6, End: 10})
	if ok && now[st:en] != a.Quote {
		t.Errorf("stale textHash: Place returned %q at [%d,%d) as the anchor %q", now[st:en], st, en, a.Quote)
	}
}

// The Book refuses a selection that splits a rune or a "\r\n" with
// ErrRange (book.go pin, base.go). MakeAnchor panics on a split rune
// (rope.Slice), which its doc does not mention, and silently accepts a
// range starting between \r and \n, stamping an anchor the Book never
// would.
func TestZZReviewAPIsMakeAnchorSplitsRune(t *testing.T) {
	s := "x é y"
	i := strings.Index(s, "é")
	func() {
		defer func() {
			if p := recover(); p != nil {
				t.Errorf("MakeAnchor on a range splitting a rune panicked (undocumented; the Book returns ErrRange): %v", p)
			}
		}()
		a, _ := MakeAnchor(rope.FromString(s), i, i+1, 0)
		if !utf8.ValidString(a.Quote) {
			t.Errorf("invalid UTF-8 quote %q", a.Quote)
		}
	}()

	crlf := "a\r\nb"
	a, _ := MakeAnchor(rope.FromString(crlf), 2, 4, 0) // "\nb", splitting \r\n
	if rope.FromString(crlf).ClipOffset(2, rope.Left) != 2 && a.QuoteLen != 0 {
		t.Errorf("MakeAnchor accepted a range starting between \\r and \\n (quote %q); the Book refuses it", a.Quote)
	}
}

// MakeAnchor is called by UI code with offsets from views that can be one
// edit behind; it panics on a range past the end instead of returning an
// error as every Book path does (ErrRange).
func TestZZReviewAPIsMakeAnchorPanicsOnBadRange(t *testing.T) {
	for _, r := range [][2]int{{0, 99}, {3, 1}, {-1, 2}} {
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("MakeAnchor(%d,%d) panicked: %v", r[0], r[1], p)
				}
			}()
			MakeAnchor(rope.FromString("abc"), r[0], r[1], 0)
		}()
	}
}

// Faithfulness: for every comment shape the Book places, Place over the
// same Anchor and SavedPos gives the same answer as place over the Comment.
func TestZZReviewAPIsPlaceMatchesPlace(t *testing.T) {
	texts := []string{"", "a", "abab ab\n", "x\r\ny é\n", strings.Repeat("ab\n", 50)}
	for _, old := range texts {
		r := rope.FromString(old)
		for s := 0; s <= len(old); s++ {
			for e := s; e <= len(old); e++ {
				if !onBoundary(old, s) || !onBoundary(old, e) {
					continue
				}
				a := makeAnchor(r, s, e, 8)
				for _, now := range texts {
					for _, saved := range []*SavedPos{nil, {FileHash: hashString(old), Start: s, End: e}, {Orphaned: true}} {
						c := &Comment{Anchor: a, Saved: saved}
						want := place(now, hashString(now), c)
						st, en, why, ok := Place(now, a, saved)
						if ok != want.ok || why != want.reason || (ok && (st != want.start || en != want.end)) {
							t.Fatalf("Place differs from place: %q [%d,%d) in %q", old, s, e, now)
						}
					}
				}
			}
		}
	}
}
