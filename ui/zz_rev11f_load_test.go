package ui

import (
	"errors"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// rev11fResult waits for the load under way to hand over, without a poll,
// and lets edit change what it hands over.
func rev11fResult(t *testing.T, w *Workspace, edit func(*rvResult)) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		w.mu.Lock()
		if res := w.rvRes; res != nil {
			edit(res)
			w.mu.Unlock()
			return
		}
		w.mu.Unlock()
	}
	t.Fatal("no load came back")
}

// SMALL. R69a: "fully reviewed items are folded when a review loads". The
// first read was torn and its re-read failed: no load has yet been shown
// whole, yet the first load's fold is spent, and the review that does load
// shows every reviewed item open.
func TestZZRev11fFirstLoadTornThenFailedNeverFolds(t *testing.T) {
	r := threeItems(t, -1)
	r.mark(0)
	r.l.Close()
	l, err := OpenLoop(r.o)
	if err != nil {
		t.Fatal(err)
	}
	r.l, r.w = l, l.W
	inRank(r.w)              // item 0 as threeItems marked it
	r.s = newSurface(t, l.W) // the first frame starts the load
	rev11fResult(t, r.w, func(res *rvResult) { res.torn = true })
	r.s.frame()
	rev11fResult(t, r.w, func(res *rvResult) { res.err = errors.New("git: index.lock") })
	r.s.frame()

	n := r.w.rv.loads
	r.w.reviewDirty.Store(true)
	r.s.until("the load that works", func() bool { return r.w.rv.loads > n && !r.w.Busy() })
	r.frames()
	r.want(0, reviewdoc.Reviewed, true)
}
