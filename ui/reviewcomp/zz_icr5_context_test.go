package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// icr5Lines is a 20-line text whose lines in changed carry "changed".
func icr5Lines(changed ...int) string {
	out := make([]string, 20)
	for i := range out {
		out[i] = "line" + string(rune('A'+i))
	}
	for _, c := range changed {
		out[c] = "changed" + out[c]
	}
	return strings.Join(out, "\n") + "\n"
}

func icr5IsAt(n int) func(*reviewdoc.Item) bool {
	want := "changedline" + string(rune('A'+n))
	return func(it *reviewdoc.Item) bool {
		return strings.Contains(string(it.Excerpts[0].Parts[0].New), want)
	}
}

func icr5Reload(t *testing.T, src *Source, vd *view.Document, base, now string, o Options) (*reviewdoc.Doc, *Snapshot) {
	t.Helper()
	iclReplaceBuf(t, vd, now)
	d, _, _ := buildReviewDocSplit(t, "f.txt", base, now, false)
	return d, src.Update(d, o)
}

// Open question (c), a neighbour vanishing on reload. A sits at line 4,
// neighbour B at line 6, so A's context below stops at line 5. The reader
// asks for one more line below (Show-more: A shows to line 6). B is then
// reverted and the review reloaded: A is the file's only item, and its
// default context alone reaches line 7. The reader's Show-more asked for
// more, never for less: A must show at least what a first build shows now
// (line 7), as editor does (there the grown count is kept: 3+1 below).
// Here the grown side keeps its absolute count (2), so the reload shows
// less than the default, and lv.shown (built at the defaults, 3 below)
// counts line 7 as A's context though no row shows it: an edit there
// drifts (un-ticks) A over a line the reader cannot see.
func TestZZICR5GrowOneThenNeighbourLeavesKeepsDefaultContext(t *testing.T) {
	base := icr5Lines()
	v1 := icr5Lines(4, 6)
	doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, v1, false)
	src := New(bufs)
	t.Cleanup(src.Close)
	o := Options{Context: 3}
	isA := icr5IsAt(4)
	aID, w1 := itemWindowLines(t, doc1, src.Update(doc1, o), vd, isA)
	if w1[0] != [2]int{1, 5} {
		t.Fatalf("premise: A shows %v, want [1 5]", w1[0])
	}
	if !src.Grow(aID, 0, 1) {
		t.Fatal("premise: Grow(0, 1) refused")
	}
	doc2, snap2 := icr5Reload(t, src, vd, base, icr5Lines(4), o)
	_, w2 := itemWindowLines(t, doc2, snap2, vd, isA)
	if w2[0][1] < 7 {
		t.Errorf("B gone: A shows %v, want at least [1 7] (default context; the reader's Show-more asked for more, the reload shows less)", w2[0])
	}
	var aCID reviewdoc.ContentID
	for _, it := range doc2.Items {
		if isA(it) {
			aCID = it.Content
		}
	}
	// edit line 7: A's drift window and its shown rows must agree
	s0 := vd.Buf.Snapshot()
	v2 := icr5Lines(4)
	off := strings.Index(v2, "lineH")
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: off, End: off + len("lineH"), Text: "editedH"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	_, w3 := itemWindowLines(t, doc2, snap2, vd, isA)
	if snap2.Drifted(aCID) && w3[0][1] < 7 {
		t.Errorf("an edit of line 7 drifted A, but A shows %v: un-ticked over a line no row of A shows", w3[0])
	}
}

// Open question (c), the reader's Show-more undone. A alone at line 4
// shows [1 7]. The reader grows it two below and shrinks it two back: the
// counts are the defaults again, nothing of the reader's remains. A new
// neighbour C then appears at line 6 on reload: A's context must stop at
// line 5, as for an excerpt the reader never touched. Here the side stays
// marked custom (its count changed once), so A keeps showing C's line 6
// and 7 as its own context. (editor: no bounding at all; this is the
// piece's own promise.)
func TestZZICR5GrowThenShrinkBackStillBoundsNewNeighbour(t *testing.T) {
	base := icr5Lines()
	v1 := icr5Lines(4)
	doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, v1, false)
	src := New(bufs)
	t.Cleanup(src.Close)
	o := Options{Context: 3}
	isA := icr5IsAt(4)
	aID, w1 := itemWindowLines(t, doc1, src.Update(doc1, o), vd, isA)
	if w1[0] != [2]int{1, 7} {
		t.Fatalf("premise: A shows %v, want [1 7]", w1[0])
	}
	if !src.Grow(aID, 0, 2) || !src.Grow(aID, 0, -2) {
		t.Fatal("premise: Grow refused")
	}
	if _, w := itemWindowLines(t, doc1, src.Current(), vd, isA); w[0] != [2]int{1, 7} {
		t.Fatalf("premise: grown and shrunk back, A shows %v, want [1 7]", w[0])
	}
	doc2, snap2 := icr5Reload(t, src, vd, base, icr5Lines(4, 6), o)
	_, w2 := itemWindowLines(t, doc2, snap2, vd, isA)
	if w2[0] != [2]int{1, 5} {
		t.Errorf("new neighbour C at line 6: A shows %v, want [1 5] (the reader's Show-more was undone; context bleeds into C)", w2[0])
	}
}

// Open question (c), zoom. A alone at line 4 shows [1 7]. The reader
// zooms it (whole file); a reload brings neighbour C at line 6; the reader
// zooms back. A's counts come back as saved before the zoom (3 and 3, the
// defaults of then) with no reload to bound them: A shows C's lines as its
// context. (editor: no bounding at all.)
func TestZZICR5UnzoomAfterNeighbourArrivesBoundsContext(t *testing.T) {
	base := icr5Lines()
	v1 := icr5Lines(4)
	doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, v1, false)
	src := New(bufs)
	t.Cleanup(src.Close)
	o := Options{Context: 3}
	isA := icr5IsAt(4)
	aID, w1 := itemWindowLines(t, doc1, src.Update(doc1, o), vd, isA)
	if w1[0] != [2]int{1, 7} {
		t.Fatalf("premise: A shows %v, want [1 7]", w1[0])
	}
	if !src.Zoom(aID) {
		t.Fatal("premise: Zoom refused")
	}
	doc2, snap2 := icr5Reload(t, src, vd, base, icr5Lines(4, 6), o)
	aID2, w2 := itemWindowLines(t, doc2, snap2, vd, isA)
	if w2[0][0] != 0 || w2[0][1] < 19 {
		t.Fatalf("premise: zoomed A shows %v after reload, want the whole file", w2[0])
	}
	if !src.Zoom(aID2) {
		t.Fatal("premise: Zoom back refused")
	}
	_, w3 := itemWindowLines(t, doc2, src.Current(), vd, isA)
	if w3[0][1] > 5 {
		t.Errorf("zoomed back with neighbour C at line 6: A shows %v, want its context to stop at line 5", w3[0])
	}
}
