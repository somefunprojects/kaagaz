package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// rev12d, R78 5: a change of size keeps the reader's place and the draft,
// and what was read to the end can still be marked as reviewed.

func rev12dWords(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "w%04d ", i)
	}
	return b.String()
}

// rev12dWordsIn are the words of the long line on the screen in pane.
func rev12dWordsIn(r *sizeRig, pane port.Rect) (first, last int) {
	first, last = -1, -1
	for _, run := range r.runs {
		if v := run.visible(); v.Dy() < run.ink.Dy()-1 || v.Min.X < pane.Min.X || v.Max.X > pane.Max.X+1 {
			continue
		}
		for _, f := range strings.Fields(run.text) {
			var n int
			if len(f) == 5 {
				if _, err := fmt.Sscanf(f, "w%04d", &n); err == nil {
					if first < 0 || n < first {
						first = n
					}
					last = max(last, n)
				}
			}
		}
	}
	return first, last
}

func rev12dResize(r *sizeRig, host bool, size float32) {
	if host {
		th := r.w.Theme()
		th.Code.Size = size
		r.w.SetTheme(th)
	} else {
		for i := 0; i < 32 && r.w.Theme().Code.Size < size; i++ {
			r.driver().Chord('=', 0)
			r.frame()
		}
	}
	r.frame()
	r.frame()
}

// Reading the middle of a long wrapped line of the change (a paragraph of
// markdown): one step of size shows the line's start instead.
func TestZZRev12dTheReviewKeepsItsPlaceInALongLine(t *testing.T) {
	for _, host := range []bool{false, true} {
		l, _ := newLoop(t)
		t.Cleanup(func() { l.Close() })
		r := newSizeRig(t, l.W)
		r.settle()
		if err := r.driver().GoTo("// Empty reports"); err != nil {
			t.Fatal(err)
		}
		r.driver().Type("// " + rev12dWords(400) + "\n")
		r.driver().Chord('S', 0)
		for end := time.Now().Add(20 * time.Second); l.W.Busy() || l.W.Document().Modified() || len(l.W.ReviewItems()) == 0; {
			if time.Now().After(end) {
				t.Fatal("premise: no review of the long line")
			}
			r.frame()
			time.Sleep(5 * time.Millisecond)
		}
		w := l.W
		w.setFocus(r.h, paneRight)
		r.settle()
		rv := w.reviewRect()
		p := port.Point{X: (rv.Min.X + rv.Max.X) / 2, Y: rv.Min.Y + 100}
		w.Event(r.h, port.ScrollEvent{Pos: p, Delta: port.Point{Y: 45 * 20}})
		r.frame()
		was, _ := rev12dWordsIn(r, w.reviewRect())
		if was < 40 {
			t.Fatalf("premise: the reader is at word %d", was)
		}
		rowWords := 12 // no more than a row holds
		rev12dResize(r, host, w.Theme().Code.Size+1)
		if now, _ := rev12dWordsIn(r, w.reviewRect()); now < was-2*rowWords {
			t.Errorf("host %v: the reader was at word %d of the line and one step put them at word %d", host, was, now)
		}
	}
}

// The box being typed in is pushed under the pane's edge, its caret with it.
func TestZZRev12dTheDraftBeingTypedStaysInView(t *testing.T) {
	for _, host := range []bool{false, true} {
		for _, size := range []float32{18, 24} {
			w, r := sizedWorkspace(t, 14, nil)
			ed, at := w.FileEditor(), 0
			for range int(w.fileRect().Dy()/21) - 2 {
				at += strings.IndexByte(ed.Text()[at:], '\n') + 1
			}
			ed.SelectRange(paneHost{r.h}, at, at+4)
			r.frame()
			r.driver().Chord('K', 0)
			r.driver().Type("qqqq")
			r.frame()
			r.frame()
			seen := func() bool {
				for _, run := range r.runs {
					if strings.Contains(run.text, "qqqq") && run.visible().Dy() >= run.ink.Dy()-1 {
						return true
					}
				}
				return false
			}
			if !seen() {
				t.Fatal("premise: the draft is not in view")
			}
			rev12dResize(r, host, size)
			if !seen() {
				t.Errorf("host %v: at %v the draft being typed is out of view", host, size)
			}
		}
	}
}

// Two panes fitted at 13 and 14 in windows that now get one, although the
// divider's own least (a gutter and four characters each) fits twice.
func TestZZRev12dTwoPanesWhereTwoFit(t *testing.T) {
	for _, c := range []struct{ width, size float32 }{{300, 13}, {320, 14}, {340, 14}} {
		w, r := sizedWorkspace(t, c.size, nil)
		r.size.X = c.width
		r.frame()
		sp := w.Theme().Space
		if c.width < 2*6*sp.Side+sp.Divider {
			t.Fatal("premise: no room for two")
		}
		if !visible(w.fileRect()) || !visible(w.reviewRect()) {
			t.Errorf("%v px at %v: one pane, where two showed before and have room: file %v review %v", c.width, c.size, w.fileRect(), w.reviewRect())
		}
	}
}

// A wheel turned after a host's change of size and before its frame is
// taken back by the caret's row being put where it was.
func TestZZRev12dAWheelAfterAHostsSizeScrolls(t *testing.T) {
	t.Skip("listed, not fixed (older): a wheel between a host resize and its frame is taken back (twelfth manager, 2026-11-23; see notes/NEXT.md)")
	w, r := sizedWorkspace(t, 14, nil)
	r.frame()
	p := port.Point{X: (w.fileRect().Min.X + w.fileRect().Max.X) / 2, Y: w.fileRect().Min.Y + 100}
	th := w.Theme()
	th.Code.Size = 15
	w.SetTheme(th)
	w.Event(r.h, port.ScrollEvent{Pos: p, Delta: port.Point{Y: 800}})
	r.frame()
	r.frame()
	if top := w.FileEditor().TopLine(); top < 20 {
		t.Errorf("the wheel turned 800 px and the top line is %d", top)
	}
}
