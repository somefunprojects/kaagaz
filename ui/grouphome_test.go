package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// A line's comments are one thing in an excerpt (fix-fl2-box): two
// excerpts of one file that both show a line put its mark and its box in
// the same one. The home is chosen by a rule that depends on the range
// (reviewcomp's Home: the excerpt whose change is nearest), so a one-line
// comment nearer the upper change and a longer one, beginning on the same
// line, nearer the lower used to put the short one's mark in the upper
// excerpt and the line's box (chosen for the group's range) in the lower.
func TestGroupMarkAndBoxInOneExcerpt(t *testing.T) {
	text := "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nl10\nl11\nl12\n"
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": text}, "a.go", nil)
	tb := w.cur
	snap := tb.doc.Buf.Snapshot()
	tx := snap.Text()
	add := func(first, last int, body string) comments.ID { // lines from 0
		a, b := tx.LineStart(first), tx.LineEnd(last)
		v, err := w.cfg.Book.Add("a.go", comments.Selection{Rev: uint64(snap.Rev()), Start: a, End: b, Quote: tx.Slice(a, b).String()}, body, comments.Human)
		if err != nil {
			t.Fatal(err)
		}
		w.bookChanged()
		return v.ID
	}
	short := add(4, 4, "short")
	long := add(4, 7, "long")
	s.frame()

	// two excerpts as Home sees them: lines 0..6 with the change on 3,
	// lines 4..11 with the change on 7; the nearest change wins
	type ex struct{ f, l, focus int }
	exs := []ex{{0, 6, 3}, {4, 11, 7}}
	home := func(first, last int) int {
		best, at := -1, -1
		for i, e := range exs {
			if e.l < first || e.f > last {
				continue
			}
			d := max(0, e.focus-last, first-e.focus)
			if best < 0 || d < best {
				best, at = d, i
			}
		}
		return at
	}
	in := func(i int) excerptIn {
		return func(snap *buffer.Snapshot, a, b int) (int, int, bool) {
			first, last := rangeLines(snap.Text(), a, b)
			return exs[i].f, exs[i].l, home(first, last) == i
		}
	}
	w.box.open = map[comments.ID]bool{short: true, long: true}
	for i := range exs {
		marked := map[comments.ID]bool{}
		for _, m := range w.marksOf(tb, in(i))(snap, 0, tx.Len()) {
			marked[comments.ID(m.ID)] = true
		}
		boxed := false
		for _, b := range w.boxesOf(tb, paneRight, in(i), 0)(snap, 400) {
			if b.Key == "c:"+string(short) || b.Key == "c:"+string(long) {
				boxed = true
			}
		}
		if (marked[short] || marked[long]) != boxed {
			t.Errorf("excerpt %d: marks %v, the line's box here %v: a mark and the box it opens in two excerpts", i, marked, boxed)
		}
		if marked[short] != marked[long] {
			t.Errorf("excerpt %d: marks %v: the line's comments are split between excerpts", i, marked)
		}
	}
}
