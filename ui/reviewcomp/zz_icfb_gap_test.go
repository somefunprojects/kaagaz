package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Promise 1 within a session: item A (line 6) is bounded to one line below
// (line 7, no item's) because item B sits on line 8. The reader deletes
// that blank-of-items line 7 (unsaved). A's counts are fixed at build time,
// so its one line below is now B's changed line: painted in A and in B until
// the next reload re-bounds.
func TestZZICFBReaderDeletesGapLineNeighbourRepeated(t *testing.T) {
	lines := make([]string, 20)
	for i := range lines {
		lines[i] = "line" + string(rune('A'+i))
	}
	newLines := append([]string(nil), lines...)
	newLines[6] = "changedA"
	newLines[8] = "changedB"
	oldSrc := strings.Join(lines, "\n") + "\n"
	newSrc := strings.Join(newLines, "\n") + "\n"
	doc, vd, bufs := buildReviewDocSplit(t, "notes.txt", oldSrc, newSrc, false)
	if len(doc.Items) != 2 {
		t.Fatalf("premise: want 2 items, got %d", len(doc.Items))
	}
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc, Options{Context: 3})
	isA := func(it *reviewdoc.Item) bool {
		return strings.Contains(string(it.Excerpts[0].Parts[0].New), "changedA")
	}
	isB := func(it *reviewdoc.Item) bool {
		return strings.Contains(string(it.Excerpts[0].Parts[0].New), "changedB")
	}
	if _, w := itemWindowLines(t, doc, src.Current(), vd, isA); w[0] != [2]int{3, 7} {
		t.Fatalf("premise: A window %v, want [3 7]", w[0])
	}

	s0 := vd.Buf.Snapshot()
	off := strings.Index(newSrc, "lineH\n")
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: off, End: off + len("lineH\n")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	_, wa := itemWindowLines(t, doc, src.Current(), vd, isA)
	_, wb := itemWindowLines(t, doc, src.Current(), vd, isB)
	if wa[0][1] >= wb[0][0] {
		t.Errorf("after the reader deletes the line between them, A paints lines %v and B %v: B's changed line painted in both", wa[0], wb[0])
	}
}
