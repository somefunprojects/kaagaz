package reviewcomp

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Helpers are this file's own so it also builds on editor db0fcddf1.

// icr7Windows is the first live window's ID of every item, by content.
func icr7Windows(s *Snapshot) map[reviewdoc.ContentID]view.ItemID {
	out := map[reviewdoc.ContentID]view.ItemID{}
	for i := range s.Len() {
		vi := s.Item(i)
		if vi.Kind != view.TextWindow || vi.Text == nil || vi.Text.Window == nil {
			continue
		}
		it := s.ItemOf(vi.ID)
		if it == nil {
			continue
		}
		if _, ok := out[it.Content]; !ok {
			out[it.Content] = vi.ID
		}
	}
	return out
}

func icr7Apply(t *testing.T, vd *view.Document, r change.Replace) {
	t.Helper()
	bs := vd.Buf.Snapshot()
	ch, err := change.New(bs.Text().Len(), r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: ch, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
}

// icr7Reach is how many excerpts of the file the drift set re-checks for
// an edit at byte a (catchUp's two binary searches, by its slack).
func icr7Reach(t *testing.T, s *Snapshot, a int) (n, slack int) {
	t.Helper()
	d := s.drift
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sync()
	if len(d.files) != 1 {
		t.Fatalf("premise: the drift set has %d files, want 1", len(d.files))
	}
	f := d.files[0]
	snap := f.buf.Snapshot()
	for _, e := range f.xs {
		st, z, ok := e.span(snap)
		if ok && z+f.slack >= a && st-f.slack <= a {
			n++
		}
	}
	return n, f.slack
}

type icr7Cost struct {
	reach, slack int
	perKey       time.Duration
}

// icr7ZoomCosts is a keystroke's reach and cost in one file of 2 000
// reviewed items 10 lines apart, before the first item is zoomed, while it
// is, and after it is zoomed back.
func icr7ZoomCosts(t *testing.T) (n int, before, zoomed, after icr7Cost) {
	t.Helper()
	n = 2000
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
	src.Update(sess.Doc(), Options{})
	settle(t, src, sess.Doc(), Options{})
	s := src.Current()
	if s.drift == nil {
		t.Fatal("premise: no drift set")
	}
	if got := s.ReviewedDrifted(); got != 0 {
		t.Fatalf("premise: %d drifted before any edit", got)
	}
	vd := bufs.docs["f.txt"]
	// the keystroke: an x typed on "line 10002", between two items
	mid := func() int {
		at := strings.Index(vd.Buf.Snapshot().Text().String(), "line 10002\n")
		if at < 0 {
			t.Fatal("premise: no line 10002")
		}
		return at + 2
	}
	measure := func() icr7Cost {
		const reps = 40
		var c icr7Cost
		c.reach, c.slack = icr7Reach(t, s, mid())
		t0 := time.Now()
		for range reps / 2 {
			a := mid()
			icr7Apply(t, vd, change.Replace{Start: a, End: a, Text: "x"})
			_ = s.ReviewedDrifted()
			icr7Apply(t, vd, change.Replace{Start: a, End: a + 1})
			_ = s.ReviewedDrifted()
		}
		c.perKey = time.Since(t0) / reps
		return c
	}
	before = measure()
	ids := icr7Windows(s)
	first := ids[sess.Doc().Items[0].Content]
	if first == 0 {
		t.Fatal("premise: the first item has no live window")
	}
	if !src.Zoom(first) {
		t.Fatal("premise: zoom refused")
	}
	if got := s.ReviewedDrifted(); got != 0 {
		t.Fatalf("premise: zoomed, %d drifted", got)
	}
	zoomed = measure()
	if !src.Zoom(first) {
		t.Fatal("premise: unzoom refused")
	}
	if got := s.ReviewedDrifted(); got != 0 {
		t.Fatalf("premise: unzoomed, %d drifted", got)
	}
	after = measure()
	t.Logf("before zoom: a keystroke re-checks %d excerpts (slack %d), %v a keystroke+frame", before.reach, before.slack, before.perKey)
	t.Logf("zoomed:      a keystroke re-checks %d excerpts (slack %d), %v a keystroke+frame", zoomed.reach, zoomed.slack, zoomed.perKey)
	t.Logf("unzoomed:    a keystroke re-checks %d excerpts (slack %d), %v a keystroke+frame", after.reach, after.slack, after.perKey)
	return n, before, zoomed, after
}

// Open question (a), R102. One file, 2 000 reviewed items 10 lines apart.
// A keystroke on a line between two items re-checks the one or two
// excerpts whose painted window it is near (catchUp's slack is the
// longest text any excerpt paints around its parts). The reader zooms the
// first item (whole file) and zooms back. What is painted is three lines
// around each part again, as before the zoom; so a keystroke must again
// re-check a handful of excerpts. Here the zoom grew the file's slack to
// the length of the file (check keeps slack in step with lv.shown, and
// slack never comes down): every keystroke after the unzoom re-checks all
// 2 000 excerpts (measured: 88 µs a keystroke and frame before, 40 ms
// after) until a reload makes a new set. On editor zoom leaves the set
// alone.
func TestZZICR7UnzoomKeepsKeystrokeReachFlat(t *testing.T) {
	n, before, _, after := icr7ZoomCosts(t)
	if after.reach > before.reach+2 {
		t.Errorf("after zoom and unzoom, a keystroke between two items re-checks %d of %d excerpts (before the zoom: %d; %v a keystroke, before %v); slack %d bytes (before: %d). R102: per-keystroke work grows with the items in the file and stays so until a reload",
			after.reach, n, before.reach, after.perKey, before.perKey, after.slack, before.slack)
	}
}

// Open question (a), R102. As above, while the first item is zoomed. Only
// the zoomed excerpt paints the line typed on besides its two
// neighbours; the other 1 997 excerpts' drift cannot change. Here one
// zoomed item makes every keystroke in its file re-check all 2 000
// (measured: 36 ms a keystroke and frame, 88 µs unzoomed): the file's one
// slack is the zoomed window's reach. On editor zoom changes no drift.
func TestZZICR7ZoomedKeystrokeReachFlat(t *testing.T) {
	n, before, zoomed, _ := icr7ZoomCosts(t)
	if zoomed.reach > before.reach+3 {
		t.Errorf("one item zoomed, a keystroke between two other items re-checks %d of %d excerpts (unzoomed: %d; %v a keystroke, unzoomed %v). R102: per-keystroke work grows with the items in the file",
			zoomed.reach, n, before.reach, zoomed.perKey, before.perKey)
	}
}

// Open question (a), R102, buffer size. One reviewed item in the middle of
// a large file (about 8 MB), zoomed. A keystroke far from its part: drift
// now reads the whole file around the part (shown.pre and shown.post are
// the file), and holds copies both out of the rope to compare them, at
// every keystroke. The cost of a keystroke must not grow with the size of
// the buffer the reader zoomed. On editor zoom changes nothing drift
// reads.
func TestZZICR7ZoomedKeystrokeCostFlatInBufferSize(t *testing.T) {
	var a, b strings.Builder
	const lines = 400_000
	for i := range lines {
		fmt.Fprintf(&a, "line %07d of a large file\n", i)
		if i == lines/2 {
			fmt.Fprintf(&b, "changed %07d of a large file\n", i)
		} else {
			fmt.Fprintf(&b, "line %07d of a large file\n", i)
		}
	}
	doc, vd, bufs := buildReviewDocSplit(t, "f.txt", a.String(), b.String(), false)
	for _, it := range doc.Items {
		it.State = reviewdoc.Reviewed
	}
	src := New(bufs)
	t.Cleanup(src.Close)
	o := Options{}
	src.Update(doc, o)
	settle(t, src, doc, o)
	s := src.Current()
	if got := s.ReviewedDrifted(); got != 0 {
		t.Fatalf("premise: %d drifted", got)
	}
	ids := icr7Windows(s)
	id := ids[doc.Items[0].Content]
	if id == 0 {
		t.Fatal("premise: no live window")
	}
	key := func() (time.Duration, uint64) {
		const reps = 20
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		t0 := time.Now()
		at := vd.Buf.Snapshot().Text().LineStart(3)
		for range reps / 2 {
			icr7Apply(t, vd, change.Replace{Start: at, End: at, Text: "x"})
			_ = s.ReviewedDrifted()
			icr7Apply(t, vd, change.Replace{Start: at, End: at + 1})
			_ = s.ReviewedDrifted()
		}
		d := time.Since(t0) / reps
		runtime.ReadMemStats(&m1)
		return d, (m1.TotalAlloc - m0.TotalAlloc) / reps
	}
	plain, plainB := key()
	if !src.Zoom(id) {
		t.Fatal("premise: zoom refused")
	}
	_ = s.ReviewedDrifted()
	zoomed, zoomedB := key()
	t.Logf("a keystroke and a frame, %d-byte file: unzoomed %v (%d B), zoomed %v (%d B)", vd.Buf.Snapshot().Text().Len(), plain, plainB, zoomed, zoomedB)
	if zoomed > 4*plain+500*time.Microsecond || zoomedB > 4*plainB+1<<20 {
		t.Errorf("one item zoomed in an %d-byte file: a keystroke far from it costs %v and allocates %d bytes (unzoomed %v, %d bytes). R102: per-keystroke work grows with the buffer's size",
			vd.Buf.Snapshot().Text().Len(), zoomed, zoomedB, plain, plainB)
	}
}
