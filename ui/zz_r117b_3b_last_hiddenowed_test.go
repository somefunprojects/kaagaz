package ui

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// R117 B 3b last review: the full load owed behind a save's rows, with the
// review hidden, must let the workspace rest: Busy is false (ed5f9cf1a) and
// no frame asks the host for another frame on the owed load's account
// (a frame loop at display rate while hidden). Shown again, exactly one
// full load comes.

type r117b3bLastCountHost struct {
	*testHost
	n int
}

func (h *r117b3bLastCountHost) Invalidate() { h.n++ }

func TestR117b3bLastHiddenOwedLoadDoesNotAskFramesForever(t *testing.T) {
	l, s, _, _ := r117b3bSaveRig(t)
	w := l.W
	fasts := w.rv.fasts
	if n := r117b3bLastAskedFrames(w, s); n > 2 {
		t.Fatalf("control: at rest before the save, %d of 50 frames asked for another", n)
	}
	release := r117b3blastHold(t)
	r117b3bSave(t, w, " println(\"hid\") ")
	s.until("the save's fast load under way", func() bool { return w.rv.loading })
	w.cfg.Layout = LayoutFile
	w.Run(s.h, CmdFilePane)
	s.frame()
	if w.reviewShown() {
		t.Fatal("premise: the review is still shown")
	}
	release()
	s.until("the save's rows landed", func() bool { return w.rv.fasts > fasts && !w.rv.loading })
	s.until("rest with the review hidden", func() bool { return !w.Busy() })
	if !w.rv.againNext || w.reviewShown() {
		t.Skipf("premise: no full load owed while hidden (owed %v, shown %v)", w.rv.againNext, w.reviewShown())
	}
	full := w.rv.loads - w.rv.fasts
	if asked := r117b3bLastAskedFrames(w, s); asked > 2 {
		t.Errorf("at rest with the review hidden (Busy false, a full load owed), %d of 50 frames asked the host for another frame: a frame loop while hidden", asked)
	}
	if w.rv.loads-w.rv.fasts != full {
		t.Errorf("a full load ran while the review was hidden")
	}
	w.Run(s.h, CmdReviewPane)
	s.until("the owed full load once shown", func() bool { return w.reviewShown() && w.rv.loads-w.rv.fasts > full && !w.Busy() })
	s.settle()
	if got := w.rv.loads - w.rv.fasts - full; got != 1 {
		t.Errorf("full loads after the review was shown again = %d, want 1", got)
	}
}

// r117b3bLastAskedFrames runs 50 frames and counts those that asked the
// host for another frame.
func r117b3bLastAskedFrames(w *Workspace, s *surface) int {
	h := &r117b3bLastCountHost{testHost: s.h}
	asked := 0
	for i := 0; i < 50; i++ {
		h.n = 0
		w.Frame(h, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: 2}, s.c, testShaper{W: 8})
		if h.n > 0 {
			asked++
		}
		time.Sleep(2 * time.Millisecond)
	}
	return asked
}
