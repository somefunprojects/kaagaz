package reviewcomp

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// The drift set (driftSet) re-checks only the excerpts an edit meets; its
// count is the full scan's after any edits: one at a time or several
// between two asks, inserts, deletes and replacements, at window edges,
// inside parts and context, and far from any.
func TestDriftSetMatchesTheFullScan(t *testing.T) {
	sess, bufs := tickSession(t, 200)
	var all []reviewdoc.ContentID
	for _, it := range sess.Doc().Items {
		all = append(all, it.Content)
	}
	if _, err := sess.MarkAll(all); err != nil {
		t.Fatal(err)
	}
	src := New(bufs)
	t.Cleanup(src.Close)
	s := src.Update(sess.Doc(), Options{})
	if s.drift == nil {
		t.Fatal("premise: the snapshot keeps no drift set")
	}
	scan := func() int {
		n := 0
		for _, list := range s.reviewedLive {
			for _, st := range list {
				if st.drifted() {
					n++
				}
			}
		}
		return n
	}
	vd := bufs.docs["f.txt"]
	edit := func(r change.Replace) {
		bs := vd.Buf.Snapshot()
		ch, err := change.New(bs.Text().Len(), r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: ch, Group: buffer.GroupNew}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string) {
		t.Helper()
		got, ok := s.reviewedDriftedIn(0, true)
		if want := scan(); !ok || got != want {
			t.Fatalf("%s: the drift set counts %d (ok %v), the full scan %d", when, got, ok, want)
		}
	}
	check("before any edit")
	// one item changed and changed back: drifted, then not
	at := strings.Index(vd.Buf.Snapshot().Text().String(), "changed 105\n")
	edit(change.Replace{Start: at + 3, End: at + 3, Text: "x"})
	if got, _ := s.reviewedDriftedIn(0, true); got != 1 {
		t.Fatalf("an edit inside one part drifts %d items, want 1", got)
	}
	check("after an edit inside a part")
	edit(change.Replace{Start: at + 3, End: at + 4})
	if got, _ := s.reviewedDriftedIn(0, true); got != 0 {
		t.Fatalf("the part as reviewed again: %d items drifted, want 0", got)
	}
	check("after the edit is taken back")
	rng := rand.New(rand.NewPCG(1, 2))
	saw := 0
	for i := range 300 {
		for range 1 + rng.IntN(3) { // several edits between two asks, now and then
			n := vd.Buf.Snapshot().Text().Len()
			a := rng.IntN(n + 1)
			switch rng.IntN(3) {
			case 0:
				edit(change.Replace{Start: a, End: a, Text: "x"})
			case 1:
				if a < n {
					edit(change.Replace{Start: a, End: min(n, a+1+rng.IntN(3))})
				}
			default:
				if a < n {
					edit(change.Replace{Start: a, End: a + 1, Text: "y\n"})
				}
			}
		}
		check("after edit round " + string(rune('0'+i%10)))
		if c, _ := s.reviewedDriftedIn(0, true); c > saw {
			saw = c
		}
	}
	if saw == 0 {
		t.Fatal("premise: no edit drifted an item")
	}
}
