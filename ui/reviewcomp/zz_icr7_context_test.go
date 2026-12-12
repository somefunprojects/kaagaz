package reviewcomp

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Helpers are this file's own so it also builds on editor db0fcddf1.

// icr7Lines is an n-line text whose lines in changed carry "changed".
func icr7Lines(n int, changed ...int) string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("line%02d", i)
	}
	for _, c := range changed {
		out[c] = "changed" + out[c]
	}
	return strings.Join(out, "\n") + "\n"
}

func icr7IsAt(n int) func(*reviewdoc.Item) bool {
	want := fmt.Sprintf("changedline%02d", n)
	return func(it *reviewdoc.Item) bool {
		return strings.Contains(string(it.Excerpts[0].Parts[0].New), want)
	}
}

func icr7CID(t *testing.T, doc *reviewdoc.Doc, pred func(*reviewdoc.Item) bool) reviewdoc.ContentID {
	t.Helper()
	for _, it := range doc.Items {
		if pred(it) {
			return it.Content
		}
	}
	t.Fatal("premise: no item matched")
	return reviewdoc.ContentID{}
}

// icr7Window is the first live window of the item pred matches.
func icr7Window(t *testing.T, doc *reviewdoc.Doc, snap *Snapshot, vd *view.Document, pred func(*reviewdoc.Item) bool) (view.ItemID, [2]int) {
	t.Helper()
	c := icr7CID(t, doc, pred)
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

// icr7Reload is the agent writing now over the buffer and the review
// reloaded against base.
func icr7Reload(t *testing.T, src *Source, vd *view.Document, base, now string, o Options) (*reviewdoc.Doc, *Snapshot) {
	t.Helper()
	s0 := vd.Buf.Snapshot()
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: 0, End: s0.Text().Len(), Text: now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	d, _, _ := buildReviewDocSplit(t, "f.txt", base, now, false)
	return d, src.Update(d, o)
}

// Open question (e). A alone at line 4 shows [1 7]. The reader shows one
// line less below: [1 6], two lines under A. An agent's write brings an
// item B at line 6: A's default below is now 1 and A stops at B ([1 5]),
// which is the piece's rule (a neighbour bounds an untouched or shrunk
// side). The next write takes B away: nothing near A has changed since
// the reader chose two lines below, and a fresh build would show three.
// A must show [1 6] again, the reader's own count (on editor A keeps
// [1 6] throughout). Here resolveSide's min(default, count) is applied to
// the count the neighbour forced, not the reader's, so A keeps one line
// below for good: each neighbour that comes and goes ratchets a shrunk
// side down, to zero after an abutting one, below both the reader's
// choice and a fresh build.
func TestZZICR7ShrinkSurvivesNeighbourComingAndGoing(t *testing.T) {
	const n = 20
	base := icr7Lines(n)
	doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, icr7Lines(n, 4), false)
	src := New(bufs)
	t.Cleanup(src.Close)
	o := Options{Context: 3}
	isA := icr7IsAt(4)
	aID, w := icr7Window(t, doc1, src.Update(doc1, o), vd, isA)
	if w != [2]int{1, 7} {
		t.Fatalf("premise: A shows %v, want [1 7]", w)
	}
	if !src.Grow(aID, 0, -1) {
		t.Fatal("premise: Grow(0, -1) refused")
	}
	if _, w := icr7Window(t, doc1, src.Current(), vd, isA); w != [2]int{1, 6} {
		t.Fatalf("premise: shrunk A shows %v, want [1 6]", w)
	}
	doc2, snap2 := icr7Reload(t, src, vd, base, icr7Lines(n, 4, 6), o)
	_, w2 := icr7Window(t, doc2, snap2, vd, isA)
	t.Logf("with B at line 6: A shows %v", w2)
	doc3, snap3 := icr7Reload(t, src, vd, base, icr7Lines(n, 4), o)
	if _, w := icr7Window(t, doc3, snap3, vd, isA); w != [2]int{1, 6} {
		t.Errorf("B came and went: A shows %v, want [1 6], the reader's Show-less (a fresh build shows [1 7])", w)
	}
}

// Open question (b). Promise 3: the drift set (Snapshot.ReviewedDrifted,
// sectionNow) agrees with reading each excerpt's drift anew, after any
// order of Grow, shrink, Zoom, the reader's own edits through the item's
// OwnEdit, other edits, undo and a rebuild. Seven reviewed items in a
// 60-line file, some close enough to bound each other.
func TestZZICR7DriftSetMatchesScanUnderContextOps(t *testing.T) {
	const n = 60
	changed := []int{4, 6, 12, 20, 22, 23 + 7, 45}
	base := icr7Lines(n)
	now := icr7Lines(n, changed...)
	for seed := uint64(1); seed <= 40; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			doc, vd, bufs := buildReviewDocSplit(t, "f.txt", base, now, false)
			for _, it := range doc.Items {
				it.State = reviewdoc.Reviewed
			}
			src := New(bufs)
			t.Cleanup(src.Close)
			o := Options{Context: 3}
			s := src.Update(doc, o)
			if s.drift == nil {
				t.Fatal("premise: no drift set")
			}
			rng := rand.New(rand.NewPCG(seed, 7))
			var log []string
			windows := func() []*view.Item {
				var out []*view.Item
				for i := range s.Len() {
					vi := s.Item(i)
					if vi.Kind == view.TextWindow && vi.Text != nil && vi.Text.Window != nil && vi.Text.OwnEdit != nil {
						out = append(out, &vi)
					}
				}
				return out
			}
			check := func() {
				t.Helper()
				d := s.drift
				d.mu.Lock()
				d.sync()
				for e, f := range d.of {
					_ = f
					if got, want := d.drifted[e], e.drifted(); got != want {
						d.mu.Unlock()
						b, a := e.X.Context()
						t.Fatalf("after %s: the drift set says drifted=%v for an excerpt (context %d,%d, zoomed %v), a fresh read says %v",
							strings.Join(log, ", "), got, b, a, e.X.Zoomed(), want)
					}
				}
				d.mu.Unlock()
			}
			check()
			lineOff := func(line int) int {
				txt := vd.Buf.Snapshot().Text()
				line = max(0, min(line, txt.LineCount()-1))
				return txt.LineStart(line)
			}
			for step := range 80 {
				ws := windows()
				if len(ws) == 0 {
					t.Fatal("premise: no live windows")
				}
				vi := ws[rng.IntN(len(ws))]
				switch op := rng.IntN(7); op {
				case 0, 1:
					a, b := rng.IntN(5)-2, rng.IntN(5)-2
					src.Grow(vi.ID, a, b)
					log = append(log, fmt.Sprintf("grow(%d,%d,%d)", vi.ID, a, b))
				case 2:
					src.Zoom(vi.ID)
					log = append(log, fmt.Sprintf("zoom(%d)", vi.ID))
				case 3: // the reader's own edit in the window, told to OwnEdit
					snap := vd.Buf.Snapshot()
					win, ok := vi.Text.Window(snap)
					if !ok {
						continue
					}
					line := win.First + rng.IntN(win.Last-win.First+1)
					at := lineOff(line)
					delta, txt := 0, "x"
					if rng.IntN(2) == 0 {
						delta, txt = 1, "y\n"
					}
					icr7Apply(t, vd, change.Replace{Start: at, End: at, Text: txt})
					s2 := vd.Buf.Snapshot()
					vi.Text.OwnEdit(s2, win.First, max(win.First, win.Last+delta))
					log = append(log, fmt.Sprintf("own(%d@%d,%q)", vi.ID, line, txt))
				case 4: // someone else's edit, anywhere
					txt := vd.Buf.Snapshot().Text()
					line := rng.IntN(txt.LineCount())
					at := lineOff(line)
					if rng.IntN(2) == 0 {
						icr7Apply(t, vd, change.Replace{Start: at, End: at, Text: "z"})
					} else if e := lineOff(line + 1); e > at {
						icr7Apply(t, vd, change.Replace{Start: at, End: e})
					}
					log = append(log, fmt.Sprintf("edit@%d", line))
				case 5:
					vd.Hist.Undo(view.Human)
					log = append(log, "undo")
				case 6:
					s = src.Update(doc, o)
					log = append(log, "rebuild")
				}
				_ = step
				if rng.IntN(3) == 0 { // now and then several ops between two frames
					check()
				}
			}
			check()
			icr7Saw += len(s.drift.drifted)
		})
	}
	if icr7Saw == 0 {
		t.Fatal("premise: no op drifted any excerpt")
	}
	t.Logf("drifted excerpts seen at the ends: %d", icr7Saw)
}

var icr7Saw int
