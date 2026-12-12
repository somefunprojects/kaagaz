package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Helpers are this file's own (not icr5's or context_bound's) so the file
// also builds on editor db0fcddf1 for comparison.

// icr6Lines is a 20-line text whose lines in changed carry "changed".
func icr6Lines(changed ...int) string {
	out := make([]string, 20)
	for i := range out {
		out[i] = "line" + string(rune('A'+i))
	}
	for _, c := range changed {
		out[c] = "changed" + out[c]
	}
	return strings.Join(out, "\n") + "\n"
}

func icr6IsAt(n int) func(*reviewdoc.Item) bool {
	want := "changedline" + string(rune('A'+n))
	return func(it *reviewdoc.Item) bool {
		return strings.Contains(string(it.Excerpts[0].Parts[0].New), want)
	}
}

func icr6CID(t *testing.T, doc *reviewdoc.Doc, pred func(*reviewdoc.Item) bool) reviewdoc.ContentID {
	t.Helper()
	for _, it := range doc.Items {
		if pred(it) {
			return it.Content
		}
	}
	t.Fatal("premise: no item matched")
	return reviewdoc.ContentID{}
}

// icr6Window is the first live window of the item pred matches.
func icr6Window(t *testing.T, doc *reviewdoc.Doc, snap *Snapshot, vd *view.Document, pred func(*reviewdoc.Item) bool) (view.ItemID, [2]int) {
	t.Helper()
	c := icr6CID(t, doc, pred)
	bs := vd.Buf.Snapshot()
	for i := range snap.Len() {
		vi := snap.Item(i)
		if vi.Kind != view.TextWindow || vi.Text == nil || vi.Text.Window == nil {
			continue
		}
		if got := snap.ItemOf(vi.ID); got == nil || got.Content != c {
			continue
		}
		win, ok := vi.Text.Window(bs)
		if !ok {
			t.Fatal("premise: window not ok")
		}
		return vi.ID, [2]int{win.First, win.Last}
	}
	t.Fatal("premise: item has no live window")
	return 0, [2]int{}
}

func icr6Replace(t *testing.T, vd *view.Document, actor buffer.ActorID, text string) {
	t.Helper()
	s0 := vd.Buf.Snapshot()
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: 0, End: s0.Text().Len(), Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: actor, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

// icr6EditWord replaces the first word in the buffer with to, as the reader.
func icr6EditWord(t *testing.T, vd *view.Document, word, to string) {
	t.Helper()
	s0 := vd.Buf.Snapshot()
	off := strings.Index(s0.Text().String(), word)
	if off < 0 {
		t.Fatalf("premise: %q not in buffer", word)
	}
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: off, End: off + len(word), Text: to})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

func icr6Reload(t *testing.T, src *Source, vd *view.Document, base, now string, o Options) (*reviewdoc.Doc, *Snapshot) {
	t.Helper()
	icr6Replace(t, vd, view.Agent, now)
	d, _, _ := buildReviewDocSplit(t, "f.txt", base, now, false)
	return d, src.Update(d, o)
}

// Open question (a). A alone at line 4 shows [1 7]. The reader shrinks
// its context below by two (Show-less): A shows [1 5]. A reload brings a
// far item at line 15 that bounds nothing of A. The reader asked for
// less, and nothing near A changed: A must still show [1 5], as editor
// does (there a kept excerpt keeps its counts). Here the floor
// max(reload default, count) undoes the reader's shrink: A shows [1 7].
func TestZZICR6ShrinkThenReloadKeepsShrink(t *testing.T) {
	base := icr6Lines()
	doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, icr6Lines(4), false)
	src := New(bufs)
	t.Cleanup(src.Close)
	o := Options{Context: 3}
	isA := icr6IsAt(4)
	aID, w1 := icr6Window(t, doc1, src.Update(doc1, o), vd, isA)
	if w1 != [2]int{1, 7} {
		t.Fatalf("premise: A shows %v, want [1 7]", w1)
	}
	if !src.Grow(aID, 0, -2) {
		t.Fatal("premise: Grow(0, -2) refused")
	}
	if _, w := icr6Window(t, doc1, src.Current(), vd, isA); w != [2]int{1, 5} {
		t.Fatalf("premise: shrunk A shows %v, want [1 5]", w)
	}
	doc2, snap2 := icr6Reload(t, src, vd, base, icr6Lines(4, 15), o)
	if _, w := icr6Window(t, doc2, snap2, vd, isA); w != [2]int{1, 5} {
		t.Errorf("reload with nothing new near A: A shows %v, want [1 5] (the reader's Show-less was thrown away)", w)
	}
}

// Open questions (a) and (c). A alone at line 4 shows [1 7]. The reader
// shrinks it below by two ([1 5]), zooms it (whole file) and zooms back,
// with no reload between. Zoom back is "as it was before the zoom":
// [1 5], as on editor. Here unzoom floors the shrunk side at the reload
// default: A comes back at [1 7].
func TestZZICR6ShrinkThenUnzoomKeepsShrink(t *testing.T) {
	base := icr6Lines()
	doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, icr6Lines(4), false)
	src := New(bufs)
	t.Cleanup(src.Close)
	o := Options{Context: 3}
	isA := icr6IsAt(4)
	aID, w1 := icr6Window(t, doc1, src.Update(doc1, o), vd, isA)
	if w1 != [2]int{1, 7} {
		t.Fatalf("premise: A shows %v, want [1 7]", w1)
	}
	if !src.Grow(aID, 0, -2) {
		t.Fatal("premise: Grow(0, -2) refused")
	}
	if !src.Zoom(aID) || !src.Zoom(aID) {
		t.Fatal("premise: Zoom refused")
	}
	if _, w := icr6Window(t, doc1, src.Current(), vd, isA); w != [2]int{1, 5} {
		t.Errorf("zoomed and back: A shows %v, want [1 5] as before the zoom", w)
	}
}

// Promise: an edit to a line nobody sees never un-ticks an item. A alone
// at line 4; the reader shrinks it below by two: A shows [1 5]; line 7
// is painted by no item. An edit there must not drift A. Here lv.shown
// still holds three lines below (the reload default), so A drifts over a
// line no row shows. (Also fails on editor: shown is built at the
// default counts there too.)
func TestZZICR6ShrunkHiddenLineEditDoesNotDrift(t *testing.T) {
	base := icr6Lines()
	doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, icr6Lines(4), false)
	src := New(bufs)
	t.Cleanup(src.Close)
	o := Options{Context: 3}
	isA := icr6IsAt(4)
	snap1 := src.Update(doc1, o)
	aID, _ := icr6Window(t, doc1, snap1, vd, isA)
	if !src.Grow(aID, 0, -2) {
		t.Fatal("premise: Grow(0, -2) refused")
	}
	snap := src.Current()
	if _, w := icr6Window(t, doc1, snap, vd, isA); w != [2]int{1, 5} {
		t.Fatalf("premise: shrunk A shows %v, want [1 5]", w)
	}
	aCID := icr6CID(t, doc1, isA)
	if snap.Drifted(aCID) {
		t.Fatal("premise: A drifted before any edit")
	}
	icr6EditWord(t, vd, "lineH", "editedH") // line 7
	if snap.Drifted(aCID) {
		t.Errorf("edit of line 7, which A no longer paints (A shows [1 5]): A drifted (un-ticks over a hidden line)")
	}
}

// Promise: an edit to a shown line always un-ticks. A at line 4,
// neighbour B at line 6: A shows [1 5]. The reader grows A two below:
// A paints [1 7], B's line 6 and line 7 under A. On editor A's shown
// (default 3 below) covers line 7 and an edit there drifts A. Here
// lv.shown stays at the bounded default (1 below): A keeps its tick over
// an edit to a line painted under it. (B, whose context reaches line 7,
// does drift.)
func TestZZICR6GrownPastNeighbourShownLineEditDrifts(t *testing.T) {
	base := icr6Lines()
	doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, icr6Lines(4, 6), false)
	src := New(bufs)
	t.Cleanup(src.Close)
	o := Options{Context: 3}
	isA := icr6IsAt(4)
	aID, _ := icr6Window(t, doc1, src.Update(doc1, o), vd, isA)
	if !src.Grow(aID, 0, 2) {
		t.Fatal("premise: Grow(0, 2) refused")
	}
	snap := src.Current()
	_, w := icr6Window(t, doc1, snap, vd, isA)
	if w[1] < 7 {
		t.Fatalf("premise: grown A shows %v, want it to reach line 7", w)
	}
	aCID := icr6CID(t, doc1, isA)
	if snap.Drifted(aCID) {
		t.Fatal("premise: A drifted before any edit")
	}
	icr6EditWord(t, vd, "lineH", "editedH") // line 7
	if !snap.Drifted(aCID) {
		t.Errorf("edit of line 7, painted under A (A shows %v): A did not drift, so its tick stands over a line it shows changed", w)
	}
}
