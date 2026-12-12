//go:build darwin && !ios && giosurface_display

package giosurface

// Second review of the embedded view (stream D), of the fix c04aa86: the
// stand-in window (DTVWindowFacade, -[GioView window]) and the other fixes.
// Same rig as view_display_test.go. One window at a time, a few seconds each.
//
//	go test -tags giosurface_display -run TestZZReview2Display -v ./backend/giosurface
//
// These two need Gio itself, so a display that is awake and unlocked. The
// rest of this review runs without one: zz_review6_native_test.go.

import (
	"errors"
	"testing"
	"time"
)

func zz2View(t *testing.T, frame [4]float32) (win uintptr, v *View, p *dprobe, nv uintptr) {
	t.Helper()
	if !dthDisplayOK() || dthScreenLocked() {
		t.Skip("no usable display (asleep or locked): NOT run")
	}
	onMainWait(func() { win = dthWindowNew(900, 600) })
	p = newProbe("R2")
	v = NewView(p, ViewOptions{Parent: win})
	v.SetFrame(frame[0], frame[1], frame[2], frame[3])
	if !waitFor(5*time.Second, func() bool { return p.snap().frames > 0 }) {
		v.Close()
		onMainWait(func() { dthWindowClose(win) })
		t.Fatalf("rig: the view never drew (Err %v)", v.Err())
	}
	nv = nativePtr(v)
	return
}

// TestZZReview2NativeParentFreedWithoutClose with a real Gio view (its
// viewDidMoveToWindow and dealloc run Gio): the host orders its window out
// and drops it without -close, the window is deallocated with the editor's
// view inside. Wanted: the process lives, the window is freed, and the view
// ends with ErrParentClosed once the host touches it. NOT run (screen
// locked); the native-rig twin passes.
func TestZZReview2DisplayParentFreedWithoutClose(t *testing.T) {
	win, v, _, _ := zz2View(t, [4]float32{100, 50, 400, 300})
	v.Focus()
	time.Sleep(200 * time.Millisecond)
	onMainWait(func() { zz2WindowDrop(win) })
	// The yardstick (mactriage 2026-11-21): a plain window shown and dropped
	// the same way. The macOS 26 guest keeps every shown window alive after
	// it is dropped or closed, a plain AppKit window with no view of ours
	// included: then the host window's being alive is AppKit's, not ours,
	// and what can be checked is that we hold it no more than AppKit holds
	// the control (retain count); whether the view ends while its parent
	// still exists is not judged.
	var ctl uintptr
	ctl = dthControl(true)
	// Several turns of the main loop: pools drain.
	for range 20 {
		onMainWait(func() {})
		time.Sleep(20 * time.Millisecond)
	}
	var listed bool
	var wins string
	var rcHost, rcCtl int
	onMainWait(func() {
		listed, wins = zz2WindowListed(win), zz2Windows()
		rcHost, rcCtl = dthWindowRC(win), dthWindowRC(ctl)
	})
	t.Logf("after the drop: window still listed=%v (rc %d; the control's %d); windows: %s", listed, rcHost, rcCtl, wins)
	if listed && (rcCtl < 0 || rcHost > rcCtl) {
		t.Errorf("the dropped host window is still alive and held beyond AppKit's own hold (rc %d, a dropped control window %d): something of ours keeps a reference to it (%s)", rcHost, rcCtl, wins)
	}
	v.SetFrame(100, 50, 420, 300) // the host touches the view: the parent is found gone
	if listed {
		// AppKit keeps the parent, so whether the view should end is not
		// this test's to say (it is not gone; a later dealloc will end it).
		select {
		case <-v.Done():
			t.Logf("the view ended (%v) though AppKit still lists its parent", v.Err())
		case <-time.After(500 * time.Millisecond):
			t.Logf("the view lives on while AppKit keeps its parent")
		}
		v.Close()
		select {
		case <-v.Done():
		case <-time.After(3 * time.Second):
			t.Errorf("Close did not end the view")
		}
		return
	}
	select {
	case <-v.Done():
		if !errors.Is(v.Err(), ErrParentClosed) {
			t.Errorf("view ended with %v, want ErrParentClosed", v.Err())
		}
	case <-time.After(3 * time.Second):
		t.Errorf("the parent window was dropped without -close and freed: the view did not end within 3 s of the next SetFrame (Err %v)", v.Err())
		v.Close()
		select {
		case <-v.Done():
		case <-time.After(3 * time.Second):
			t.Errorf("and Close did not end it either")
		}
	}
}

// A frame larger than the GPU can back (Metal: 16384 px a side; here
// 9000 pt wide on a 2x display, or any garbage size from a layout pass that
// has not settled) makes Gio's frame fail. Before the fix that closed the
// host's window; now the stand-in turns it into closing the VIEW, for good:
// one bad SetFrame and the editor pane is gone, Err is a GPU error, and the
// host has to build a new one. A view that cannot be drawn at a size should
// wait for a size it can be drawn at, like the empty frame does.
func TestZZReview2DisplayOversizedFrameEndsView(t *testing.T) {
	win, v, p, _ := zz2View(t, [4]float32{100, 50, 400, 300})
	defer func() {
		v.Close()
		<-v.Done()
		onMainWait(func() { dthWindowClose(win) })
	}()
	v.SetFrame(0, 0, 9000, 300)
	time.Sleep(500 * time.Millisecond)
	v.SetFrame(100, 50, 400, 300) // the layout settles
	f0 := p.snap().frames
	v.SetFrame(100, 50, 410, 300)
	redrew := waitFor(2*time.Second, func() bool { return p.snap().frames > f0 })
	select {
	case <-v.Done():
		t.Fatalf("one oversized SetFrame ended the view for good: Err = %v", v.Err())
	default:
	}
	if !redrew {
		t.Errorf("after an oversized SetFrame the view no longer draws (frames stay at %d)", f0)
	}
}
