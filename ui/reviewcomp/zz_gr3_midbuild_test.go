package reviewcomp

import (
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// gr3KeyOf is the live key of the excerpt the item pred picks (the first).
func gr3KeyOf(t *testing.T, src *Source, doc *reviewdoc.Doc, pred func(*reviewdoc.Item) bool) string {
	t.Helper()
	for _, it := range doc.Items {
		if !pred(it) {
			continue
		}
		src.mu.Lock()
		defer src.mu.Unlock()
		for k, x := range src.live {
			if x != nil && x.cid == it.Content {
				return k
			}
		}
	}
	t.Fatal("premise: no live excerpt for the item")
	return ""
}

// gr3StepPressing runs the build begun on src in one-tick slices and calls
// press once, right after the build has bound (used) key, before it commits.
func gr3StepPressing(t *testing.T, src *Source, key string, press func()) {
	t.Helper()
	pressed := false
	for !src.Step(1, 0) {
		if !pressed && src.bd != nil && src.bd.b.used[key] {
			press()
			pressed = true
		}
	}
	if !pressed {
		t.Fatal("premise: build committed before the item was bound")
	}
}

// A reused excerpt (its resolved count equals what it paints) whose neighbour
// arrived in this build: a mid-build Show less that lands on the OLD default
// is recorded against that old default as "back to default" and deletes the
// entry. The commit leaves the excerpt painting the old default (3 lines into
// the new neighbour) and the very next reload, where nothing changed for A,
// snaps it to the new default (1). What the reader set and saw does not
// survive a reload of an unchanged item.
func TestZZGR3MidBuildPressToOldDefaultSurvivesNextReload(t *testing.T) {
	base := gr2MakeLines(30)
	v1 := gr2MakeLines(30, 15) // A at 15: [12 18]
	doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, v1, false)
	src := New(bufs)
	t.Cleanup(src.Close)
	o := Options{Context: 3}
	aID, w1 := itemWindowLines(t, doc1, src.Update(doc1, o), vd, gr2IsAt(15))
	if w1[0] != [2]int{12, 18} {
		t.Fatalf("premise: A shows %v, want [12 18]", w1[0])
	}
	if !src.Grow(aID, 2, 0) { // grown 5 above: [10 18]
		t.Fatal("premise: Grow(2, 0) failed")
	}
	key := gr3KeyOf(t, src, doc1, gr2IsAt(15))

	// v2: neighbour B at 13 (A's default above becomes 1); A resolves to
	// max(1, 5) = 5 == painted, so the build reuses A's excerpt.
	v2 := gr2MakeLines(30, 13, 15)
	gr2ReplaceBuf(t, vd, v2)
	doc2, _, _ := buildReviewDocSplit(t, "f.txt", base, v2, false)
	src.Begin(doc2, o)
	var aID2 view.ItemID = aID
	gr3StepPressing(t, src, key, func() {
		if !src.Grow(aID2, -2, 0) { // 5 -> 3 (the old default)
			t.Fatal("premise: mid-build Grow(-2, 0) failed")
		}
	})
	_, wA := itemWindowLines(t, doc2, src.Current(), vd, gr2IsAt(15))

	// v3: an unrelated far item C at 27: A unchanged, its neighbours unchanged.
	v3 := gr2MakeLines(30, 13, 15, 27)
	gr2ReplaceBuf(t, vd, v3)
	doc3, _, _ := buildReviewDocSplit(t, "f.txt", base, v3, false)
	_, wB := itemWindowLines(t, doc3, src.Update(doc3, o), vd, gr2IsAt(15))
	if wA[0] != wB[0] {
		t.Errorf("A painted %v after the build the reader pressed Show less in, then %v after a reload that changed nothing near A (reader context lost)", wA[0], wB[0])
	}
}
