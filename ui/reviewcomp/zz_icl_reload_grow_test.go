package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

func iclReplaceBuf(t *testing.T, vd *view.Document, text string) {
	t.Helper()
	s0 := vd.Buf.Snapshot()
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: 0, End: s0.Text().Len(), Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

// Growing an item downward into a neighbour (Show-more below) must not disable
// neighbour bounding on the untouched top side when a new neighbour appears
// above on reload, nor leave the untouched top side's drift window covering the
// new neighbour's changed line.
func TestZZICLGrowBelowStillBoundsNewNeighbourAboveOnReload(t *testing.T) {
	ls := make([]string, 20)
	for i := range ls {
		ls[i] = "line" + string(rune('A'+i))
	}
	makeText := func(changed ...int) string {
		out := append([]string(nil), ls...)
		for _, c := range changed {
			out[c] = "changed" + out[c]
		}
		return strings.Join(out, "\n") + "\n"
	}
	base := makeText()
	v1 := makeText(4, 6) // A at 4, B at 6: A shows [1, 5]
	doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, v1, false)
	src := New(bufs)
	t.Cleanup(src.Close)
	o := Options{Context: 3}
	isA := func(it *reviewdoc.Item) bool {
		return strings.Contains(string(it.Excerpts[0].Parts[0].New), "changed"+ls[4])
	}

	aID, w1 := itemWindowLines(t, doc1, src.Update(doc1, o), vd, isA)
	if w1[0] != [2]int{1, 5} {
		t.Fatalf("premise: A shows %v, want [1 5]", w1[0])
	}
	// Reader grows A downward into B (untouched above: cb==3).
	if !src.Grow(aID, 0, 2) {
		t.Fatal("premise: Grow(0, 2) refused")
	}

	// Reload: a new neighbour item C appears ABOVE A at line 2.
	v2 := makeText(2, 4, 6)
	iclReplaceBuf(t, vd, v2)
	doc2, _, _ := buildReviewDocSplit(t, "f.txt", base, v2, false)
	snap2 := src.Update(doc2, o)
	_, w2 := itemWindowLines(t, doc2, snap2, vd, isA)
	if w2[0] != [2]int{3, 7} {
		t.Errorf("after new neighbour C at line 2: A shows %v, want [3 7] (must keep Show-more below to line 7 while bounding untouched top context to line 3 before C)", w2[0])
	}

	// Editing C's line 2 must not drift A (C is a separate neighbour item above A).
	var aCID reviewdoc.ContentID
	for _, it := range doc2.Items {
		if isA(it) {
			aCID = it.Content
		}
	}
	s0 := vd.Buf.Snapshot()
	off := strings.Index(v2, "changed"+ls[2])
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: off, End: off + len("changed"+ls[2]), Text: "editedC"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if snap2.Drifted(aCID) {
		t.Errorf("editing new neighbour C at line 2 drifted A even though C is a separate neighbour above A")
	}
}

// A reader grows item A downward into neighbour B (so A shows lines 1..7),
// then B is reverted and reloaded so A is the only item in the file (default
// Context=3 below covers lines 5..7). Editing line 6 (now an unchanged line
// within A's default context and visible in A's window) must drift A.
func TestZZICLGrownItemDriftsOnDefaultContextAfterNeighbourLeaves(t *testing.T) {
	ls := make([]string, 20)
	for i := range ls {
		ls[i] = "line" + string(rune('A'+i))
	}
	makeText := func(changed ...int) string {
		out := append([]string(nil), ls...)
		for _, c := range changed {
			out[c] = "changed" + out[c]
		}
		return strings.Join(out, "\n") + "\n"
	}
	base := makeText()
	v1 := makeText(4, 6) // A at 4, B at 6: A bounded to [1, 5]
	doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, v1, false)
	src := New(bufs)
	t.Cleanup(src.Close)
	o := Options{Context: 3}
	isA := func(it *reviewdoc.Item) bool {
		return strings.Contains(string(it.Excerpts[0].Parts[0].New), "changed"+ls[4])
	}

	aID, w1 := itemWindowLines(t, doc1, src.Update(doc1, o), vd, isA)
	if w1[0] != [2]int{1, 5} {
		t.Fatalf("premise: A shows %v, want [1 5]", w1[0])
	}
	if !src.Grow(aID, 0, 2) {
		t.Fatal("premise: Grow(0, 2) refused")
	}

	// B is reverted and reloaded: A is now the sole item in the file.
	v2 := makeText(4)
	iclReplaceBuf(t, vd, v2)
	doc2, _, _ := buildReviewDocSplit(t, "f.txt", base, v2, false)
	snap2 := src.Update(doc2, o)
	_, w2 := itemWindowLines(t, doc2, snap2, vd, isA)
	if w2[0] != [2]int{1, 7} {
		t.Fatalf("premise: after B reverted, A shows %v, want [1 7]", w2[0])
	}

	// Edit line 6 (unchanged, 2 lines below A, within default Context=3 and visible in A).
	var aCID reviewdoc.ContentID
	for _, it := range doc2.Items {
		if isA(it) {
			aCID = it.Content
		}
	}
	s0 := vd.Buf.Snapshot()
	off := strings.Index(v2, ls[6])
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: off, End: off + len(ls[6]), Text: "editedLine6"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if !snap2.Drifted(aCID) {
		t.Errorf("editing visible default-context line 6 after neighbour B left did not drift A (lv.shown stayed stuck at after=1)")
	}
}
