package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// Review of 7eb91838b, open question 1: a pure deletion (a whole Go
// declaration removed) right above a changed declaration. The deletion has
// no lines of its own: its excerpt is anchored on the next line, here the
// unchanged first line of func chg. That line belongs to no item, so the
// promise "unchanged lines that belong to no item still show as context"
// keeps it in chg's excerpt. Today the anchor counts as the deletion's
// line, so chg's excerpt starts at its body ("\tx := 2") with no func line
// above it, and the func line shows only at the foot of the deleted
// function's item.
func TestZZICSPureDeletionAnchorStaysNeighbourContext(t *testing.T) {
	head := []string{"package p", "", "func keep0() {}", "func keep1() {}", "func keep2() {}"}
	tail := []string{"func tail0() {}", "func tail1() {}", "func tail2() {}", "func tail3() {}", ""}
	oldSrc := strings.Join(append(append(append([]string{}, head...),
		"func gone() {", "\tprintln(1)", "}",
		"func chg() int {", "\tx := 1", "\treturn x", "}"), tail...), "\n")
	newSrc := strings.Join(append(append(append([]string{}, head...),
		"func chg() int {", // 5: unchanged, the deletion's anchor
		"\tx := 2",         // 6: chg's change
		"\treturn x", "}"), tail...), "\n")
	doc, vd, bufs := buildReviewDocSplit(t, "a.go", oldSrc, newSrc, true)
	if len(doc.Items) != 2 {
		t.Fatalf("premise: %d items, want 2 (func gone, func chg)", len(doc.Items))
	}
	src := New(bufs)
	t.Cleanup(src.Close)
	snap := src.Update(doc, Options{Context: 3})
	_, gone := itemWindowLines(t, doc, snap, vd, func(it *reviewdoc.Item) bool { return strings.Contains(strings.Join(it.Decls, ","), "gone") })
	_, chg := itemWindowLines(t, doc, snap, vd, func(it *reviewdoc.Item) bool { return strings.Contains(strings.Join(it.Decls, ","), "chg") })
	if chg[0][0] > 5 {
		t.Errorf("func chg's excerpt shows lines %v: its unchanged line 5 (\"func chg() int {\", no item's line) is cut from its context, shown only by func gone's excerpt %v", chg[0], gone[0])
	}
}
