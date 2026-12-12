package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// bgAt is the background the file pane's editor paints last at byte off
// (its decor spans are opaque fills, painted in order: the last wins).
func bgAt(w *Workspace, off int) port.Color {
	snap := w.cur.doc.Buf.Snapshot()
	var c port.Color
	for _, d := range w.cur.ed.Decor(snap, 0, snap.Text().Len()) {
		if d.Bg != 0 && d.From <= off && off < d.To {
			c = d.Bg
		}
	}
	return c
}

// MUST STILL BE TRUE (decor): comment tints stay visible with find's
// tints. A match on a commented word must look different from a match on
// a word with no comment; here the find tint, an opaque fill painted after
// the comment's, hides the comment's range wherever a match lies on it
// (search for the word you commented on and its comment tint is gone).
func TestZZRevFindCommentTintHiddenUnderMatch(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc}) // beta at 6, 17, 22
	w.cur.ed.SelectRange(s.h, 17, 21)
	s.frame()
	s.chord('k', 0)
	if !w.Composing() {
		t.Fatal("no comment box")
	}
	s.typ("why beta here")
	s.press(port.KeyEnter, 0)
	s.frame()
	commented := bgAt(w, 18)
	if commented == 0 {
		t.Fatal("the comment's range has no tint")
	}
	w.cur.ed.SelectRange(s.h, 0, 0)
	s.chord('f', 0)
	s.typ("beta") // current: the one at 6; 17 (commented) and 22 (not) are plain matches
	s.frame()
	if got := w.FindCount(); got != "1 of 3" {
		t.Fatalf("count %q", got)
	}
	if a, b := bgAt(w, 18), bgAt(w, 23); a == b {
		t.Fatalf("a match on the commented word paints %v, the same as a match on a plain word: the comment's tint is gone while find is open", a)
	}
}
