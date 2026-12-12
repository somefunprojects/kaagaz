package reviewcomp

import (
	"strings"
	"testing"
)

// Promise 1: no repeated lines between adjacent items of one file. A whole
// Go function deleted right above a changed one (an everyday edit): the
// deletion owns no target lines, so it makes no span and func chg's context
// is not bounded by it. chg's window starts three lines up, takes in the
// deletion's anchor, and the file's diff paints the deleted function's
// removed rows inside chg's excerpt as well as in func gone's own item: all
// three removed lines show twice, one item under the other.
func TestZZICFBDeletedNeighbourRowsNotRepeated(t *testing.T) {
	head := []string{"package p", "", "func keep0() {}", "func keep1() {}", "func keep2() {}"}
	tail := []string{"func tail0() {}", "func tail1() {}", "func tail2() {}", "func tail3() {}", ""}
	oldSrc := strings.Join(append(append(append([]string{}, head...),
		"func gone() {", "\tprintln(\"gone body\")", "}",
		"func chg() int {", "\tx := 1", "\treturn x", "}"), tail...), "\n")
	newSrc := strings.Join(append(append(append([]string{}, head...),
		"func chg() int {", "\tx := 2", "\treturn x", "}"), tail...), "\n")
	doc, _, bufs := buildReviewDocSplit(t, "a.go", oldSrc, newSrc, true)
	if len(doc.Items) != 2 {
		t.Fatalf("premise: %d items, want 2 (func gone, func chg)", len(doc.Items))
	}
	th := tintTheme()
	src := New(bufs)
	t.Cleanup(src.Close)
	o := tintOpts(th)
	o.Context = 3
	src.Update(doc, o)
	rig := newTintRig(t, src, 60)
	g := rig.frame()
	var rows []int
	var dump []string
	for r := 0; r < g.Rows; r++ {
		dump = append(dump, g.RowText(r))
		if strings.Contains(g.RowText(r), "gone body") {
			rows = append(rows, r)
		}
	}
	if len(rows) == 0 {
		t.Fatalf("premise: the deleted body is not painted:\n%s", strings.Join(dump, "\n"))
	}
	if len(rows) > 1 {
		t.Errorf("func gone's removed row is painted %d times (rows %v): once in its own item and again in func chg's context:\n%s",
			len(rows), rows, strings.Join(dump[:32], "\n"))
	}
}
