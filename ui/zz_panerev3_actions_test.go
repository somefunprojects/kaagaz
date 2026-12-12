package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// Review of the pane, round 3 (adversarial). Promise attacked (ui/shown.go):
// "an action is aimed at what the screen shows ... if the last frame did not
// paint the pane as it is now, the action does nothing, says so".
//
// "As it is now" is checked by the document alone (reviewPainted: the
// composite the last frame painted). Where the rows stand in the pane is
// not part of it. A window delivers a wheel and a press between two frames
// whenever a frame is late. If the press found its row through the list as
// the wheel left it, it would land on the mark control that the wheel
// brought under the pointer, which no frame has painted there: the reader
// pressed the box of one item and the mark of another is toggled (taken
// back, with no check at all: an unmark needs no receipt). (Ported from
// the plain-text pane, retired: the same press, on the code view.)

func twoItemsAsCode(t *testing.T) (*Loop, *surface, *Driver) {
	t.Helper()
	l, _ := newLoop(t)
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	for _, at := range []string{"// Point is", "func Dist"} {
		if err := d.GoTo(at); err != nil {
			t.Fatal(err)
		}
		d.Type("// a line\n")
	}
	d.Chord('S', 0)
	s.until("the review of the saved edits", func() bool { return !l.W.Document().Modified() && !l.W.Busy() && len(l.W.ReviewItems()) == 2 })
	d.Chord('R', port.ModAlt)
	s.frame()
	s.frame()
	if l.W.codeList() == nil {
		t.Fatal("the pane does not show the code view")
	}
	return l, s, d
}

func itemStates(w *Workspace) string {
	var b strings.Builder
	for _, it := range w.rv.shown.Items {
		b.WriteString(it.State.String() + " ")
	}
	return b.String()
}

func TestZZPanerev3PressAfterWheelTogglesTheItemPainted(t *testing.T) {
	l, s, d := twoItemsAsCode(t)
	defer l.Close()
	w := l.W
	// a short window, so that the text can move by the distance between
	// the two titles. Changed (plain text retired): 600, tall enough that it
	// paints both mark controls of the List at once
	s.size.Y = 600
	s.frame()
	s.frame()

	// the second item is reviewed, by the book: every line of it on screen
	for i := 0; i < 40 && w.Summary().Reviewed == 0; i++ {
		if err := w.ShowReviewItem(s.h, 1); err != nil {
			t.Fatal(err)
		}
		s.frame()
		if i > 0 {
			w.Event(s.h, port.ScrollEvent{Pos: port.Point{X: w.reviewRect().Min.X + 40, Y: w.reviewRect().Min.Y + 20}, Delta: port.Point{Y: float32(42 * i)}})
			s.frame()
		}
		d.Press("ctrl-alt-E") // R115: a tick at once (the take-back of an unread mark is gone)
		s.frame()
	}
	if w.Summary().Reviewed != 1 || w.rv.shown.Items[1].State != reviewdoc.Reviewed {
		t.Fatalf("premise: the second item could not be marked: %q, states %s", w.Message(), itemStates(w))
	}

	// how far apart the two mark controls are; then the first one's at p1
	if err := w.ShowReviewItem(s.h, 0); err != nil {
		t.Fatal(err)
	}
	s.frame()
	s.frame()
	p1, ok1 := w.ReviewMarkPoint(0)
	q2, ok2 := w.ReviewMarkPoint(1)
	dist := q2.Y - p1.Y
	if !ok1 || !ok2 || dist <= 0 {
		t.Fatalf("premise: the mark controls were not found (%v %v, %v apart)", p1, q2, dist)
	}
	before := itemStates(w)

	// the wheel, and the press before any frame: the screen still shows the
	// first item's box at p1
	w.Event(s.h, port.ScrollEvent{Pos: p1, Delta: port.Point{Y: dist}})
	d.Click(p1, 1)
	after := itemStates(w)
	w.Run(s.h, CmdFoldReviewed) // Changed (R69a): a mark folds; both opened by key, so the wheel's distance is the one measured
	s.frame()
	if q, ok := w.ReviewMarkPoint(1); !ok || q.Y < p1.Y-1 || q.Y > p1.Y+1 {
		t.Fatalf("premise: the wheel did not bring the second item's box to %v: %v %v", p1, q, ok)
	}

	switch {
	case after == before:
		// nothing done: the press was dropped. It must have been said.
		if !strings.Contains(w.Message(), "nothing done") {
			t.Fatalf("the press was dropped without a word: message %q", w.Message())
		}
	case strings.HasPrefix(after, "reviewed ") && strings.HasSuffix(strings.TrimSpace(after), "reviewed"):
		// the first item, the one whose box the screen showed at p1
	default:
		t.Fatalf("the screen showed the box of the FIRST item at %v; a wheel and a press between two frames changed the items from [%s] to [%s]: the press acted on the title the wheel brought there, which no frame had painted (message %q)",
			p1, strings.TrimSpace(before), strings.TrimSpace(after), w.Message())
	}
}

// "A load cut short by the clock is read again ... and not shown meanwhile"
// (refineCoarse; DECISIONS: shown, the reader's items became others and came
// back, each under a "changed" banner).
//
// The loader reloads the SESSION off the UI goroutine (sess.ReloadWith), so
// while the pane waits for the better read the session already holds the
// coarse document, and only poll declines to show it. Everything else that
// calls refreshReview puts the session's document into the pane: b (More,
// the base in full), which is not gated because "it has no target", and
// any accepted mark or unmark. Under the load that makes diffs coarse the
// reader who presses b sees his items become others at once.
func TestZZPanerev3CoarseLoadIsNotShownByAnotherRefresh(t *testing.T) {
	l, s, d := twoItemsAsCode(t)
	defer l.Close()
	w := l.W
	fine := len(w.rv.shown.Items)

	// from here every diff is cut short on the first two tries; the third
	// gets all the time it needs
	was := reviewDeadline
	reviewDeadline = func(try int) time.Duration {
		if try < 2 {
			return time.Nanosecond
		}
		return time.Minute
	}
	defer func() { reviewDeadline = was }()

	rewriteSample(t, w, "// Point is", "// one more line\n// Point is")
	// events only; stop at the moment the first coarse load was taken in
	// and the pane decided to read again instead of showing it
	for end := time.Now().Add(20 * time.Second); w.rv.coarse == 0; {
		if time.Now().After(end) {
			t.Skipf("premise: no coarse load came in (%d loads, %q)", w.rv.loads, w.Message())
		}
		w.Event(s.h, port.FocusEvent{Focused: true})
		time.Sleep(time.Millisecond)
	}
	if w.rv.coarseKept || w.rv.coarse != 1 {
		t.Skipf("premise: coarse %d kept %v", w.rv.coarse, w.rv.coarseKept)
	}
	for _, it := range w.rv.shown.Items {
		if it.Header.Coarse {
			t.Fatal("poll itself showed the coarse load")
		}
	}

	// the base in full (the claim row's More): nothing to do with the items
	snap := w.ReviewComposite()
	pressed := false
	for i := 0; i < snap.Len() && !pressed; i++ {
		if p, ok := w.ReviewList().ActionPoint(snap.Item(i).ID, reviewcomp.ActClaim); ok {
			d.Click(reviewPoint(w, p), 1)
			pressed = true
		}
	}
	if !pressed {
		t.Fatal("premise: no More on the claim row")
	}

	coarse := 0
	for _, it := range w.rv.shown.Items {
		if it.Header.Coarse {
			coarse++
		}
	}
	if coarse > 0 {
		t.Fatalf("while the pane was reading a coarse load again (try %d of %d, not kept), b put it on the screen: %d items (%d coarse) where the reader had %d; the better read then takes them away again",
			w.rv.coarse, coarseTries, len(w.rv.shown.Items), coarse, fine)
	}
}
