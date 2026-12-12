package reviewcomp

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// BIG (R102): Snapshot.Item(laneHead) calls sectionNow, which scans every
// reviewed live item in s.reviewedLive[ln] on every frame. With 2,500
// reviewed live items in a section, one edit outside every hunk forces
// s.Item(laneHead) to re-check all 2,500 items on that frame.
func TestZZStSectionNow2500ItemsCost(t *testing.T) {
	measure := func(n int) (cleanNS float64, postEditAllocs float64, postEditNS float64) {
		sess, bufs := tickSession(t, n)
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
		lh := laneHeads(s)[0]
		if box := laneBox(t, s, lh); box.Mark != view.MarkDone {
			t.Fatalf("premise: want MarkDone, got %v", box.Mark)
		}
		const reps = 50
		t0 := time.Now()
		for range reps {
			_ = s.Item(lh)
		}
		cleanNS = float64(time.Since(t0).Nanoseconds()) / reps

		vd := bufs.docs["f.txt"]
		edit := func() {
			bs := vd.Buf.Snapshot()
			ch, err := change.New(bs.Text().Len(), change.Replace{Start: 0, End: 0, Text: "x"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: ch, Group: buffer.GroupNew}); err != nil {
				t.Fatal(err)
			}
		}
		edit()
		t1 := time.Now()
		it := s.Item(lh)
		postEditNS = float64(time.Since(t1).Nanoseconds())
		if box := laneBox(t, s, lh); box.Mark != view.MarkDone {
			t.Fatalf("premise: edit on line 0 drifted an item: got %v (%+v)", box.Mark, it.Head)
		}
		postEditAllocs = testing.AllocsPerRun(5, func() {
			edit()
			_ = s.Item(lh)
		})
		return cleanNS, postEditAllocs, postEditNS
	}

	c25, a25, e25 := measure(25)
	c2500, a2500, e2500 := measure(2500)
	t.Logf("clean s.Item(laneHead): 25 items = %.0fns, 2500 items = %.0fns (%.1fx)", c25, c2500, c2500/max(c25, 1))
	t.Logf("post-edit s.Item(laneHead): 25 items = %.0fns (%.0f allocs), 2500 items = %.0fns (%.0f allocs) (%.1fx time, %.1fx allocs)",
		e25, a25, e2500, a2500, e2500/max(e25, 1), a2500/max(a25, 1))
	if a2500 > a25*4+100 {
		t.Fatalf("Snapshot.Item(laneHead) after an edit outside all hunks scales with item count (R102): %.0f allocs (%.0fns) at 25 items vs %.0f allocs (%.0fns) at 2500 items",
			a25, e25, a2500, e2500)
	}
}
