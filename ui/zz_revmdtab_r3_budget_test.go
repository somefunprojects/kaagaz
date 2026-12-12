package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// TestZZRevMdTabR3ManyAddedTablesAllShow: a Markdown file added whole with
// five tables, each well under a frame's grid budget, all five together over
// it (mdtable.go gridShapes). Every table is in its item's window, all its
// lines added: each shows its box once the review has painted a few frames.
// The budget is the List's per frame (lookupGrid); the review's item editors
// must count against it, not against a count that never resets.
func TestZZRevMdTabR3ManyAddedTablesAllShow(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Tables\n\n")
	for k := range 5 {
		fmt.Fprintf(&b, "| h%d a | h%d b | h%d c | h%d d |\n|---|---|---|---|\n", k, k, k, k)
		for r := range 60 {
			fmt.Fprintf(&b, "| %d %d | x | y | z |\n", k, r)
		}
		b.WriteString("\n")
	}
	neu := b.String()
	r := fabNew(t, "feat", map[string]string{"n.txt": "one\n", "doc.md": "# Tables\n"})
	defer r.close()
	r.write("doc.md", neu)
	r.open("n.txt")
	r.s.size = port.Point{X: 1100, Y: 20000} // every item on the screen
	r.s.settle()
	for range 30 {
		r.s.frame()
	}
	got := 0
	for _, k := range mdRevBoxes(r, "doc.md") {
		if strings.HasPrefix(k, "mdgrid:") {
			got++
		}
	}
	if got != 5 {
		t.Fatalf("%d of 5 added tables show their box after 30 frames: %v", got, mdRevBoxes(r, "doc.md"))
	}
}
