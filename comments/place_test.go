package comments

import (
	"errors"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/rope"
)

// MakeAnchor and Place, the exported form of the re-anchoring rule, used
// to rebind an anchor to new text without a Comment or a Book.
func TestMakeAnchorAndPlace(t *testing.T) {
	old := "func a() {\n\treturn 1\n}\n\nfunc b() {\n\treturn 1\n}\n"
	text := rope.FromString(old)
	s := strings.Index(old, "func b")
	e := len(old)
	a := mustAnchor(t, text, s, e, 0)
	if a != makeAnchor(text, s, e, defaultMaxQuote) {
		t.Fatalf("MakeAnchor with maxQuote 0 is not the Book's default anchor")
	}
	if a.Quote != old[s:e] || a.Prefix != old[:s] || a.Suffix != "" || a.Lines != (Lines{5, 7}) {
		t.Fatalf("anchor %+v", a)
	}

	// Moved: lines added above.
	moved := "// x\n" + old
	if st, en, r, ok := Place(moved, a, nil); !ok || moved[st:en] != a.Quote || r != ReasonNone {
		t.Fatalf("moved: %d %d %q %v", st, en, r, ok)
	}

	// A one-line quote occurring twice: Prefix and Suffix pick it.
	ret := strings.LastIndex(old, "\treturn 1\n")
	a1 := mustAnchor(t, text, ret, ret+len("\treturn 1\n"), 0)
	if st, _, _, ok := Place(old, a1, nil); !ok || st != ret {
		t.Fatalf("context did not pick the second copy: %d %v", st, ok)
	}
	// Both copies' context changed: ambiguous, not guessed.
	other := strings.ReplaceAll(old, "func", "fn")
	if _, _, r, ok := Place(other, a1, nil); ok || r != ReasonQuoteAmbiguous {
		t.Fatalf("ambiguous: %q %v", r, ok)
	}
	// Gone.
	if _, _, r, ok := Place("nothing here", a, nil); ok || r != ReasonQuoteNotFound {
		t.Fatalf("not found: %q %v", r, ok)
	}

	// A saved position: taken as is in the same text, sticky when orphaned.
	saved := &SavedPos{FileHash: hashString(old), Start: 0, End: 4}
	if st, en, _, ok := Place(old, a, saved); !ok || st != 0 || en != 4 {
		t.Fatalf("saved offsets: %d %d %v", st, en, ok)
	}
	if st, _, _, ok := Place(moved, a, saved); !ok || moved[st:st+6] != "func b" {
		t.Fatalf("saved position of another text must be ignored: %d %v", st, ok)
	}
	if _, _, r, ok := Place(old, a, &SavedPos{Orphaned: true}); ok || r != ReasonTextDeleted {
		t.Fatalf("orphaned: %q %v", r, ok)
	}

	// A truncated quote is found by its hash.
	at := mustAnchor(t, text, s, e, 8)
	if !at.Truncated() {
		t.Fatal("expected a truncated quote")
	}
	if st, en, _, ok := Place(moved, at, nil); !ok || moved[st:en] != old[s:e] {
		t.Fatalf("truncated: %d %d %v", st, en, ok)
	}

	// A point anchor sits between its prefix and suffix.
	pt := mustAnchor(t, text, s, s, 0)
	if st, en, _, ok := Place(moved, pt, nil); !ok || st != en || !strings.HasPrefix(moved[st:], "func b") {
		t.Fatalf("point: %d %d %v", st, en, ok)
	}
}

// Place agrees with place, which every Book path uses, on random anchors,
// texts and saved positions; and whatever it places holds the quote
// exactly (or the saved position in its own text).
func TestPlaceAgreesWithPlace(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	word := func(n int) string {
		var b strings.Builder
		for range n {
			b.WriteByte("ab \n"[rng.IntN(4)])
		}
		return b.String()
	}
	for i := range 5000 {
		old := word(1 + rng.IntN(40))
		s := rng.IntN(len(old) + 1)
		e := s + rng.IntN(len(old)-s+1)
		a := mustAnchor(t, rope.FromString(old), s, e, []int{0, 2, 4}[rng.IntN(3)])
		now := word(rng.IntN(5)) + old[:rng.IntN(len(old)+1)] + word(rng.IntN(5)) + old[rng.IntN(len(old)+1):]
		var saved *SavedPos
		if rng.IntN(3) == 0 {
			saved = &SavedPos{FileHash: hashString(old), Start: s, End: e, Orphaned: rng.IntN(4) == 0}
		}
		hash := hashString(now)
		st, en, r, ok := Place(now, a, saved)
		pl := place(now, hash, &Comment{Anchor: a, Saved: saved})
		if ok != pl.ok || st != pl.start || en != pl.end || r != pl.reason {
			t.Fatalf("case %d: Place %d %d %q %v, place %+v", i, st, en, r, ok, pl)
		}
		if ok && a.QuoteLen > 0 && !(saved != nil && saved.FileHash == hash) && now[st:en] != old[s:e] {
			t.Fatalf("case %d: placed %q, quote %q", i, now[st:en], old[s:e])
		}
	}
}

func mustAnchor(t *testing.T, text rope.Rope, start, end, maxQuote int) Anchor {
	t.Helper()
	a, err := MakeAnchor(text, start, end, maxQuote)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// MakeAnchor refuses what Book.Add refuses: a range outside the text, or
// ending inside a rune or between \r and \n.
func TestMakeAnchorRefusesBadRanges(t *testing.T) {
	text := rope.FromString("a\r\né")
	for _, r := range [][2]int{{-1, 1}, {2, 1}, {0, 99}, {2, 3}, {0, 2}, {4, 5}} {
		if _, err := MakeAnchor(text, r[0], r[1], 0); !errors.Is(err, ErrRange) {
			t.Errorf("MakeAnchor(%d, %d): %v, want ErrRange", r[0], r[1], err)
		}
	}
	if _, err := MakeAnchor(text, 1, 3, 0); err != nil {
		t.Errorf("whole \\r\\n refused: %v", err)
	}
}

// Place hashes the text itself: a saved position with an empty or stale
// FileHash is not taken on the caller's word.
func TestPlaceIgnoresSavedOfAnotherText(t *testing.T) {
	old := "alpha beta gamma\n"
	a := mustAnchor(t, rope.FromString(old), 6, 10, 0)
	now := "gamma beta alpha\n"
	for _, fh := range []string{"", hashString(old)} {
		st, en, _, ok := Place(now, a, &SavedPos{FileHash: fh, Start: 0, End: 4})
		if !ok || now[st:en] != "beta" || st != 6 {
			t.Errorf("FileHash %q: %d %d %v", fh, st, en, ok)
		}
	}
}
