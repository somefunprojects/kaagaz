package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// A tour's words (its paragraphs and its stops' sentences) are CellWords,
// drawn at the code's size; its title and "N of M" are as before, and a
// review order's notes stay CellText (the interface face, small).
func TestTourWordsRowsAreCellWords(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "c line 2", "c line 7", "d line 4")
	p := x.l.W.listResults()
	if p == nil {
		t.Fatal("no tour tab")
	}
	snap := p.list.Src.Snapshot()
	words := map[string]bool{}
	for i := range snap.Len() {
		hd := snap.Item(i).Head
		if hd == nil {
			continue
		}
		for _, c := range hd.Cells {
			switch {
			case c.Role == view.CellWords:
				words[c.Text] = true
			case c.Role == view.CellText:
				t.Errorf("a tour row holds CellText %q", c.Text)
			case hd.Kind == view.HeadLane && c.Role != view.CellTitle:
				t.Errorf("the title row holds %v %q", c.Role, c.Text)
			}
		}
	}
	for _, w := range []string{"The answer: c hands over to d, once.", "Here c starts.", "And here, further down, c ends.", "d takes it."} {
		if !words[w] {
			t.Errorf("%q is not CellWords (words: %v)", w, words)
		}
	}
	row := orderStopRow(0, orderStop{name: "a.go", from: 1, to: 2, note: "a note"}, true, false)
	for _, c := range row.Cells {
		if c.Role == view.CellWords || strings.Contains(c.Text, "a note") && c.Role != view.CellText {
			t.Errorf("a review order's note is %v", c.Role)
		}
	}
}
