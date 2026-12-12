package ui

import (
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// R117 B 3b review (last): the full load behind a burst of saves comes
// once, and never starts in the frame that lands or paints the save's rows.

// holdReads makes each review load wait at its tree read until released.
func r117b3blastHold(t *testing.T) (release func()) {
	t.Helper()
	gate := make(chan struct{})
	var once sync.Once
	was := testHookTreeRead
	testHookTreeRead = func() { <-gate }
	rel := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(func() { rel(); testHookTreeRead = was })
	return rel
}

// Save A's fast load is under way when save B comes. A's rows land and B's
// fast load starts; B's rows land. The full load behind the burst must come
// once, and not start in the frame that lands B's rows.
func TestR117b3blastSaveDuringFastLoadOneFullLoad(t *testing.T) {
	l, s, _, _ := r117b3bSaveRig(t)
	w := l.W
	fasts, full := w.rv.fasts, w.rv.loads-w.rv.fasts
	release := r117b3blastHold(t)
	r117b3bSave(t, w, " println(\"one\") ")
	s.until("save A's fast load under way", func() bool { return w.rv.loading })
	r117b3bSave(t, w, " println(\"two\") ")
	s.frame() // B's save seen (pollTab): the review is dirty, the load waits
	release()
	startedBeside := false
	for i := 0; i < 20000 && (w.Busy() || w.rv.again || w.rv.againNext || w.rv.loading); i++ {
		before := w.rv.fasts
		s.frame()
		if w.rv.fasts > before && w.rv.fasts >= fasts+2 && w.rv.loading && len(w.rv.saved) == 0 {
			startedBeside = true // B's rows landed in this frame and a load (the full one) started with them
		}
	}
	s.settle()
	if w.rv.fasts < fasts+2 {
		t.Skipf("the two saves were read in one fast load (fasts %d → %d): the case did not arise", fasts, w.rv.fasts)
	}
	if startedBeside {
		t.Errorf("the full load started in the frame that landed save B's rows")
	}
	if got := w.rv.loads - w.rv.fasts - full; got != 1 {
		t.Errorf("full loads after the burst = %d, want 1", got)
	}
}

// The loader's result is taken at an event's poll (a pointer move between
// frames). The next frame paints the save's rows: the full load must not
// start in it.
func TestR117b3blastRowsLandedAtEventFullLoadNotInPaintingFrame(t *testing.T) {
	l, s, _, _ := r117b3bSaveRig(t)
	w := l.W
	fasts := w.rv.fasts
	release := r117b3blastHold(t)
	r117b3bSave(t, w, " println(\"ev\") ")
	s.until("save's fast load under way", func() bool { return w.rv.loading })
	release()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(time.Millisecond) {
		w.mu.Lock()
		ready := w.rvRes != nil
		w.mu.Unlock()
		if ready {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the fast load never finished")
		}
	}
	w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: 5, Y: 5}})
	if w.rv.fasts == fasts {
		t.Fatal("the event's poll did not take the save's rows")
	}
	if w.rv.loading {
		t.Fatalf("the full load started at the event that landed the rows")
	}
	s.frame() // paints the save's rows
	if w.rv.loading {
		t.Errorf("the full load started in the frame that paints the save's rows (they landed at an event's poll)")
	}
	s.settle()
}
