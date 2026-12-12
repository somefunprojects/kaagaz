//go:build darwin && !ios

package giosurface

import (
	"errors"
	"testing"
	"time"
)

// Close of a view that is waiting its turn to create its Gio window never
// finishes while the gate is held: View.run blocks in acquireWindowGate,
// which nothing can interrupt. The gate is held by a standalone window
// (Run) until its FIRST FRAME (gio.go, loop), so a standalone window that
// does not draw (application hidden, window miniaturized or of no size when
// it opens) blocks every NewView in the process, and Close/Done of those
// views, for as long as that lasts. A closed view must end without the gate.
func TestZZReviewCloseWhileWaitingForTheWindowGate(t *testing.T) {
	held := acquireWindowGate() // a window being created that has not drawn yet
	defer held.release()

	v, _, m := testView(ViewOptions{Parent: 1}, false)
	registered := make(chan bool, 1)
	registered <- true
	go v.run(&focusClient{}, registered)
	time.Sleep(100 * time.Millisecond)
	select {
	case <-v.Done():
		if errors.Is(v.Err(), ErrNoDisplay) {
			t.Skip("no usable display: the view ended before it reached the gate")
		}
		t.Fatalf("rig: the view ended early: %v", v.Err())
	default:
	}
	v.Close()
	m.turn()
	select {
	case <-v.Done():
	case <-time.After(2 * time.Second):
		t.Error("Close of a view waiting for the window gate: Done not closed after 2 s; it ends only when the other window draws")
		held.release() // let the goroutine go
		<-v.Done()
	}
}
