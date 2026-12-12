package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// A load whose diff the clock cut short (a loaded machine kept the loader
// off the processor past its deadline) is not the review the pane keeps:
// it is read again with more time. Here the first try of every load gets a
// nanosecond.
func TestCoarseLoadIsReadAgain(t *testing.T) {
	was := reviewDeadline
	reviewDeadline = func(try int) time.Duration {
		if try == 0 {
			return time.Nanosecond
		}
		return time.Minute
	}
	defer func() { reviewDeadline = was }()
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	for _, at := range []string{"// Point is", "func Dist", "func (r Rect) Center"} {
		if err := d.GoTo(at); err != nil {
			t.Fatal(err)
		}
		d.Type("// a line\n")
	}
	d.Chord('S', 0)
	s.until("the review of the saved edits", func() bool { return !l.W.Document().Modified() && !l.W.Busy() && len(l.W.ReviewItems()) > 0 })
	w := l.W
	for _, it := range w.rv.shown.Items {
		if it.Header.Coarse {
			t.Fatalf("the pane keeps a review cut short by the clock (%d items, %d loads)", len(w.rv.shown.Items), w.rv.loads)
		}
	}
	if got := len(w.ReviewItems()); got != 3 {
		t.Fatalf("%d items for three edits in three declarations", got)
	}
	if w.rv.coarse != 0 || w.rv.coarseKept {
		t.Fatalf("after a fine load: coarse %d kept %v", w.rv.coarse, w.rv.coarseKept)
	}
}

// A diff that stays coarse however long it gets is shown as it is, and the
// pane comes to rest: no load after load.
func TestCoarseLoadThatStaysCoarseComesToRest(t *testing.T) {
	was := reviewDeadline
	reviewDeadline = func(int) time.Duration { return time.Nanosecond }
	defer func() { reviewDeadline = was }()
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	if err := d.GoTo("// Point is"); err != nil {
		t.Fatal(err)
	}
	d.Type("// a line\n")
	d.Chord('S', 0)
	s.until("the review of the saved edit", func() bool { return !l.W.Document().Modified() && !l.W.Busy() && len(l.W.ReviewItems()) > 0 })
	w := l.W
	if !w.rv.coarseKept {
		t.Fatalf("a diff coarse at every try is not kept: coarse %d after %d loads", w.rv.coarse, w.rv.loads)
	}
	// At least 20 frames, then on till the workspace rests: other finite
	// work may start meanwhile (git blame, 700 ms after the last key, under
	// load lands in these frames and is Busy for a few frames; 2026-12-08),
	// but no load of the review may.
	loads := w.rv.loads
	deadline := time.Now().Add(20 * time.Second) // settle's own limit on a loaded machine
	for i := 0; i < 20 || w.Busy(); i++ {
		s.frame()
		if w.rv.loads != loads {
			t.Fatalf("the pane keeps loading a review that stays coarse: %d loads, then %d", loads, w.rv.loads)
		}
		if time.Now().After(deadline) {
			t.Fatalf("a review that stays coarse never comes to rest: %d loads, %s", w.rv.loads, stuckState(w, nil))
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// A draft on removed lines has its mark only on the removed rows of the
// review pane. While a multibuffer is in the pane's place its row in the
// tray is the one place it is on the screen: it is listed whatever else the
// tray has to show (more comments than rows, an old one selected).
func TestTrayAlwaysListsADraftWithNoOtherPlace(t *testing.T) {
	l, s, d := codeSurface(t)
	// Changed (merge of R37 stream-b): the comment edit on type Point is now a Logic
	// item above Area; a taller window keeps Area's removed rows in view.
	s.size.Y = 1400
	s.frame()
	defer l.Close()
	w := l.W
	rewriteSample(t, w, "\tw := r.Dx()\n\th := r.Dy()\n\treturn w * h\n", "\treturn r.Dx() * r.Dy()\n")
	s.until("the write and the reload", func() bool {
		snap := w.ReviewComposite()
		return !w.Busy() && snap.Doc != nil && len(snap.Doc.Items) == 2 && strings.Contains(w.Text(), "return r.Dx() * r.Dy()")
	})
	s.frame()
	at, ok := w.CodeRemovedPoint("h := r.Dy()")
	if !ok {
		t.Fatalf("no removed row in view:\n%s", dump(w))
	}
	d.Click(at, 1)
	s.frame()
	d.Type("why inline?")
	d.Key(port.KeyEnter, 0)
	s.settle()
	vs := l.Book.ListBase("")
	if len(vs) != 1 {
		t.Fatalf("%d comments on removed lines: %q", len(vs), w.Message())
	}
	base := vs[0].ID

	tv := w.FileEditor().TextView()
	var first comments.ID
	for i := 0; i < trayMax+3; i++ {
		a, b := tv.Text.LineStart(i), tv.Text.LineEnd(i)
		if a == b {
			b = a + 1
		}
		v, err := l.Book.Add(Sample, comments.Selection{Rev: uint64(tv.Rev), Start: a, End: b, Quote: tv.Text.Slice(a, b).String()}, fmt.Sprintf("c%d", i), comments.Human)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = v.ID
		}
	}
	s.settle()

	// in the code view the draft has its mark: the tray lists the newest
	// rows as ever
	if _, ok := w.ReviewList().MarkPoint(string(base)); !ok {
		t.Fatalf("no mark on the removed row:\n%s", dump(w))
	}
	// a multibuffer in the review pane's place: no removed row shows the
	// draft, so no mark anywhere; with the oldest comment selected the
	// window of rows starts there, and the draft is still listed
	if err := w.OpenMultibuffer(s.h, []string{Sample + ":1-3"}); err != nil {
		t.Fatal(err)
	}
	s.frame()
	if w.codeList() != nil || !w.placeless(&vs[0]) {
		t.Fatal("premise: the draft still has a place in the review pane")
	}
	w.traySel = first
	s.frame()
	s.frame()
	ids, _, _ := w.TrayRows()
	if !slices.Contains(ids, base) || !slices.Contains(ids, first) {
		t.Fatalf("the tray lists %d rows, the selected one %v, the draft with no other place %v", len(ids), slices.Contains(ids, first), slices.Contains(ids, base))
	}
	if w.drafts() != trayMax+4 {
		t.Fatalf("drafts %d", w.drafts())
	}
}
