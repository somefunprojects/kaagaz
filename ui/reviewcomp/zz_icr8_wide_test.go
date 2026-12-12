package reviewcomp

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Open question (d), R102. One file, 2 000 reviewed items 10 lines apart.
// The reader has asked for one more line under each (Show more, Grow(0,
// 1)): every window paints four lines below its part, still far short of
// the next item. A keystroke on a line between two items can change the
// drift of the one or two windows that paint it, as before the grows.
// Here a grown side puts its excerpt in its file's wide set, and every
// edit to the file re-checks every wide excerpt: the keystroke re-checks
// all 2 000 (each a ChangesSince from its clean revision and a focus
// compare). On editor db0fcddf1 Grow changes nothing the drift set reads,
// so the keystroke costs what it did. Typing a new line inside an item's
// context (ownEdit) grows that side too, so a reader who edits in many
// items' context gets here without asking for more lines.
func TestZZICR8GrownItemsKeystrokeCostFlat(t *testing.T) {
	const n = 2000
	// premise: two like sessions, one grown, timed in turn (best of three
	// each), so a burst of machine load lands on both rather than on the
	// second timing alone
	type side struct {
		s     *Snapshot
		vd    *view.Document
		src   *Source
		sess  *reviewdoc.Session
		grown int
	}
	setup := func() *side {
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
		if got := s.ReviewedDrifted(); got != 0 {
			t.Fatalf("premise: %d drifted before any edit", got)
		}
		return &side{s: s, vd: bufs.docs["f.txt"], src: src, sess: sess}
	}
	plainSide, wideSide := setup(), setup()
	ids := icr7Windows(wideSide.s)
	for _, it := range wideSide.sess.Doc().Items {
		if id := ids[it.Content]; id != 0 && wideSide.src.Grow(id, 0, 1) {
			wideSide.grown++
		}
	}
	grown := wideSide.grown
	if grown < n/2 {
		t.Fatalf("premise: %d of %d items grown", grown, n)
	}
	if got := wideSide.s.ReviewedDrifted(); got != 0 {
		t.Fatalf("premise: grown, %d drifted", got)
	}
	once := func(sd *side) time.Duration {
		const reps = 40
		at := strings.Index(sd.vd.Buf.Snapshot().Text().String(), "line 10002\n")
		if at < 0 {
			t.Fatal("premise: no line 10002")
		}
		a := at + 2
		t0 := time.Now()
		for range reps / 2 {
			icr7Apply(t, sd.vd, change.Replace{Start: a, End: a, Text: "x"})
			_ = sd.s.ReviewedDrifted()
			icr7Apply(t, sd.vd, change.Replace{Start: a, End: a + 1})
			_ = sd.s.ReviewedDrifted()
		}
		return time.Since(t0) / reps
	}
	plain, wide := time.Duration(1<<62), time.Duration(1<<62)
	for range 3 {
		plain = min(plain, once(plainSide))
		wide = min(wide, once(wideSide))
	}
	t.Logf("a keystroke and a frame between two items: %v; with %d items grown by a line: %v (%.1fx)", plain, grown, wide, float64(wide)/float64(max(plain, 1)))
	if wide > 4*plain+300*time.Microsecond {
		t.Errorf("%d items each shown one line more: a keystroke between two of them costs %v, %v before. R102: per-keystroke work grows with the grown items in the file", grown, wide, plain)
	}
}
