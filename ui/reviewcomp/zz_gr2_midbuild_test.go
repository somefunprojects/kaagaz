package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

func gr2MakeLines(n int, changed ...int) string {
	ls := make([]string, n)
	for i := range ls {
		ls[i] = "line_" + string(rune('a'+(i/26))) + string(rune('a'+(i%26)))
	}
	for _, c := range changed {
		ls[c] = "changed_" + ls[c]
	}
	return strings.Join(ls, "\n") + "\n"
}

func gr2IsAt(n int) func(*reviewdoc.Item) bool {
	want := "changed_line_" + string(rune('a'+(n/26))) + string(rune('a'+(n%26)))
	return func(it *reviewdoc.Item) bool {
		return strings.Contains(string(it.Excerpts[0].Parts[0].New), want)
	}
}

func gr2ReplaceBuf(t *testing.T, vd *view.Document, text string) {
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

// Mid-build Zoom followed by single-side Grow(0, -1) on a reused excerpt leaves
// x.before == composite.Whole while ending zoom (x.zoomed == false). At commit,
// reconcileMidGrows computes db = wantB - cb = wantB - Whole and passes that
// delta to X.Grow, which clamps min(x.before, f) before adding db:
// max(0, min(Whole, f) + (wantB - Whole)) == 0.
// The top side (whether untouched default 3 or reader-grown 5) is wiped to 0
// lines, painting less than a fresh build.
func TestZZGR2MidBuildZoomThenGrowDoesNotWipeUntouchedSide(t *testing.T) {
	t.Run("untouched_top_not_wiped_below_default", func(t *testing.T) {
		base := gr2MakeLines(30)
		v1 := gr2MakeLines(30, 15) // A at line 15: [12 18], f=15, room=14
		doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, v1, false)
		src := New(bufs)
		t.Cleanup(src.Close)
		o := Options{Context: 3}
		aID, w1 := itemWindowLines(t, doc1, src.Update(doc1, o), vd, gr2IsAt(15))
		if w1[0] != [2]int{12, 18} {
			t.Fatalf("premise: A shows %v, want [12 18]", w1[0])
		}

		// Start a sliced build of v2 where an unrelated far-away item B appears
		// at line 28 so A is reused (same defBefore=3, defAfter=3).
		v2 := gr2MakeLines(30, 15, 28)
		gr2ReplaceBuf(t, vd, v2)
		doc2, _, _ := buildReviewDocSplit(t, "f.txt", base, v2, false)
		src.Begin(doc2, o)
		acted := false
		for !src.Step(1, 0) {
			if !acted && src.bd != nil && (len(src.bd.b.later) > 0 || len(src.bd.b.live) > 0) {
				if !src.Zoom(aID) {
					t.Fatal("premise: mid-build Zoom failed")
				}
				if !src.Grow(aID, 0, -1) {
					t.Fatal("premise: mid-build Grow(0, -1) after Zoom failed")
				}
				acted = true
			}
		}
		if !acted {
			t.Fatal("premise: build committed before mid-build Zoom+Grow ran")
		}
		_, w2 := itemWindowLines(t, doc2, src.Current(), vd, gr2IsAt(15))
		if w2[0][0] > 12 {
			t.Errorf("after mid-build Zoom + Grow(0, -1): A shows %v, top side wiped to %d lines above (want at least default 3 lines, first <= 12)", w2[0], 15-w2[0][0])
		}
	})

	t.Run("grown_top_not_wiped_to_zero", func(t *testing.T) {
		base := gr2MakeLines(30)
		v1 := gr2MakeLines(30, 15) // A at line 15: [12 18]
		doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, v1, false)
		src := New(bufs)
		t.Cleanup(src.Close)
		o := Options{Context: 3}
		aID, w1 := itemWindowLines(t, doc1, src.Update(doc1, o), vd, gr2IsAt(15))
		if w1[0] != [2]int{12, 18} {
			t.Fatalf("premise: A shows %v, want [12 18]", w1[0])
		}
		// Reader grows top side by +2 -> [10 18] (cb=5).
		if !src.Grow(aID, 2, 0) {
			t.Fatal("premise: Grow(2, 0) failed")
		}

		// Start a sliced build of v2 where A is reused (still cb=5, ca=3).
		v2 := gr2MakeLines(30, 15, 28)
		gr2ReplaceBuf(t, vd, v2)
		doc2, _, _ := buildReviewDocSplit(t, "f.txt", base, v2, false)
		src.Begin(doc2, o)
		acted := false
		for !src.Step(1, 0) {
			if !acted && src.bd != nil && (len(src.bd.b.later) > 0 || len(src.bd.b.live) > 0) {
				if !src.Zoom(aID) {
					t.Fatal("premise: mid-build Zoom failed")
				}
				if !src.Grow(aID, 0, -1) {
					t.Fatal("premise: mid-build Grow(0, -1) after Zoom failed")
				}
				acted = true
			}
		}
		if !acted {
			t.Fatal("premise: build committed before mid-build Zoom+Grow ran")
		}
		_, w2 := itemWindowLines(t, doc2, src.Current(), vd, gr2IsAt(15))
		if w2[0][0] > 10 {
			t.Errorf("after mid-build Zoom + Grow(0, -1) on top-grown item: A shows %v, want first <= 10 (grown top side lost/wiped to %d lines above)", w2[0], 15-w2[0][0])
		}
	})
}

// Mid-build shrink on an item near BOF (f=2 < Context=3) while a sliced build
// rebuilds its excerpt with defBefore=3: lv2.X has cb=3 while f=2. At commit,
// reconcileMidGrows computes db = wantB(1) - cb(3) = -2 and calls X.Grow(-2, 0),
// which clamps min(3, 2) + (-2) = 0 — over-shrinking A to 0 lines above ([2 5])
// instead of the 1 line above ([1 5]) the reader chose.
func TestZZGR2MidBuildShrinkNearBOFDoesNotOvershrinkRebuiltExcerpt(t *testing.T) {
	base := gr2MakeLines(20)
	v1 := gr2MakeLines(20, 2, 4) // A at line 2 (f=2, defBefore=3, defAfter=1 -> [0 3]), B at line 4
	doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, v1, false)
	src := New(bufs)
	t.Cleanup(src.Close)
	o := Options{Context: 3}
	aID, w1 := itemWindowLines(t, doc1, src.Update(doc1, o), vd, gr2IsAt(2))
	if w1[0] != [2]int{0, 3} {
		t.Fatalf("premise: A shows %v, want [0 3]", w1[0])
	}

	// Start sliced build of v2 where B is gone: A's defAfter changes 1->3, so
	// b.bind builds a fresh excerpt lv2 with (before=3, after=3).
	v2 := gr2MakeLines(20, 2)
	gr2ReplaceBuf(t, vd, v2)
	doc2, _, _ := buildReviewDocSplit(t, "f.txt", base, v2, false)
	src.Begin(doc2, o)
	shrank := false
	for !src.Step(1, 0) {
		if !shrank && src.bd != nil && len(src.bd.b.live) > 0 {
			// Shrink top of old A (f=2, cb=3 -> min(3,2)-1 = 1 line above: [1 3]).
			if !src.Grow(aID, -1, 0) {
				t.Fatal("premise: mid-build Grow(-1, 0) failed")
			}
			shrank = true
		}
	}
	if !shrank {
		t.Fatal("premise: build committed before lv2 was built")
	}
	_, w2 := itemWindowLines(t, doc2, src.Current(), vd, gr2IsAt(2))
	if w2[0] != [2]int{1, 5} {
		t.Errorf("after commit: A shows %v, want [1 5] (mid-build shrink near BOF over-shrank rebuilt excerpt)", w2[0])
	}
}
