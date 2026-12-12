package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Review of 7eb91838b, open question 1 (reload): the reader's Show-more is
// told apart from the default by "the counts equal the last build's
// bounded counts" (lv.shown). A reader grows an item to exactly what a
// later reload bounds it to; after one more reload that equality makes the
// reader's lines look like the default, and they are dropped when the
// neighbour comes back. Promise: Show-more works as today (a reload keeps
// the counts the reader grew to).
func TestZZICSShowMoreSurvivesNeighbourLeavingAndReturning(t *testing.T) {
	ls := make([]string, 20)
	for i := range ls {
		ls[i] = "line" + string(rune('A'+i))
	}
	text := func(changed ...int) string {
		out := slices2(ls)
		for _, c := range changed {
			out[c] = "changed" + out[c]
		}
		return strings.Join(out, "\n") + "\n"
	}
	base := text()
	v1 := text(4, 6) // A at 4, B at 6: A's context below stops at line 5
	doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, v1, false)
	src := New(bufs)
	t.Cleanup(src.Close)
	o := Options{Context: 3}
	isA := func(it *reviewdoc.Item) bool {
		return strings.Contains(string(it.Excerpts[0].Parts[0].New), "changed"+ls[4])
	}
	aID, w := itemWindowLines(t, doc1, src.Update(doc1, o), vd, isA)
	if w[0] != [2]int{1, 5} {
		t.Fatalf("premise: A shows %v, want [1 5]", w[0])
	}
	if !src.Grow(aID, 0, 2) { // the reader: two more lines below, into B
		t.Fatal("premise: Grow refused")
	}
	set := func(s string) {
		s0 := vd.Buf.Snapshot()
		old := s0.Text().String()
		if old == s {
			return
		}
		// the one line that differs
		a := 0
		for a < len(old) && a < len(s) && old[a] == s[a] {
			a++
		}
		a = strings.LastIndexByte(old[:a], '\n') + 1
		eo, es := strings.IndexByte(old[a:], '\n')+a, strings.IndexByte(s[a:], '\n')+a
		cs, err := change.New(s0.Text().Len(), change.Replace{Start: a, End: eo, Text: s[a:es]})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: s0.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		if vd.Buf.Snapshot().Text().String() != s {
			t.Fatal("premise: buffer not set")
		}
	}
	reload := func(s string) [2]int {
		set(s)
		d, _, _ := buildReviewDocSplit(t, "f.txt", base, s, false)
		_, w := itemWindowLines(t, d, src.Update(d, o), vd, isA)
		return w[0]
	}
	if got := reload(text(4)); got != [2]int{1, 7} { // B reverted: A keeps the reader's lines
		t.Fatalf("B gone: A shows %v, want [1 7]", got)
	}
	if got := reload(text(4)); got != [2]int{1, 7} { // a reload that changes nothing
		t.Fatalf("again: A shows %v, want [1 7]", got)
	}
	if got := reload(text(4, 6)); got != [2]int{1, 7} {
		t.Errorf("B back: A shows %v, want [1 7] (the reader grew it to line 7; the reload took the Show-more away)", got)
	}
}

func slices2(s []string) []string { return append([]string(nil), s...) }
