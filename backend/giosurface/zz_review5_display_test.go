//go:build darwin && !ios && giosurface_display

package giosurface

// Review of the embedded view (stream D): the defects that need AppKit.
// Same rig as view_display_test.go (its TestMain, probe and helpers). Each
// test opens one window for a few seconds and fails for one defect.
//
//	go test -tags giosurface_display -run TestZZReviewDisplay -v ./backend/giosurface
//
// Written with the screen locked: these compile and were NOT run.

import (
	"testing"
	"time"
)

// zzrView opens a host window with one view placed at frame, and waits for
// its first frame.
func zzrView(t *testing.T, frame [4]float32) (win uintptr, v *View, p *dprobe, nv uintptr, closeWin func()) {
	t.Helper()
	if !dthDisplayOK() || dthScreenLocked() {
		t.Skip("no usable display (asleep or locked): NOT run")
	}
	onMainWait(func() { win = dthWindowNew(900, 600) })
	closed := false
	closeWin = func() {
		if !closed {
			closed = true
			onMainWait(func() { dthWindowClose(win) })
		}
	}
	p = newProbe("R")
	v = NewView(p, ViewOptions{Parent: win})
	v.SetFrame(frame[0], frame[1], frame[2], frame[3])
	if !waitFor(5*time.Second, func() bool { return p.snap().frames > 0 }) {
		v.Close()
		closeWin()
		t.Fatalf("rig: the view never drew (Err %v)", v.Err())
	}
	nv = nativePtr(v)
	return
}

// When Gio cannot render a frame (no drawable, a lost device, any gpu
// error) it calls its driver's Perform(ActionClose) itself (gioui.org
// v0.10.3 app/window.go, processFrame), which is performClose: on
// [view window] (app/os_macos.go, Perform/closeWindow). For an embedded
// view that window is the HOST's: a rendering failure in one editor pane
// presses the close button of the harness window. The README lists
// Window.Perform as "never called after creation"; this call is Gio's own.
// The view may end with an error; the host's window must stay.
func TestZZReviewDisplayRenderErrorClosesHostWindow(t *testing.T) {
	win, v, _, nv, closeWin := zzrView(t, [4]float32{100, 50, 400, 300})
	defer closeWin()
	var broke bool
	onMainWait(func() { broke = zzrBreakRenderer(nv) })
	if !broke {
		v.Close()
		t.Skip("the view has no Metal layer (nometal build?): fault not injected")
	}
	v.SetFrame(100, 50, 420, 300) // a new size: a frame is drawn
	ended := false
	select {
	case <-v.Done():
		ended = true
	case <-time.After(3 * time.Second):
	}
	var visible bool
	onMainWait(func() { visible = zzrWindowVisible(win) })
	if !visible {
		t.Fatalf("a render error in the embedded view closed the HOST window (view Err: %v)", v.Err())
	}
	if !ended {
		v.Close()
		t.Skip("the injected fault did not make Gio's frame fail: nothing shown either way")
	}
}

// SetFrame takes a rectangle from the TOP left of the content area, the
// native frame is kept from the BOTTOM left (AppKit, no autoresizing mask),
// and plan() skips a frame equal to the last one applied. When the window's
// height changes and the host lays out again to the same rectangle (a pane
// of fixed size at the top or left, a toolbar-height editor), nothing is
// applied and the view sits off by the change in height.
func TestZZReviewDisplaySameFrameAfterParentGrows(t *testing.T) {
	win, v, _, nv, closeWin := zzrView(t, [4]float32{100, 50, 400, 300})
	defer closeWin()
	defer v.Close()
	want := [4]float64{100, 50, 400, 300}
	var got [4]float64
	if !waitFor(2*time.Second, func() bool { onMainWait(func() { got = dthViewFrame(win, nv) }); return near4(want, got, 0.5) }) {
		t.Fatalf("rig: placed at %v, want %v", got, want)
	}
	onMainWait(func() {
		dthWindowResize(win, 900, 760) // the user drags the bottom edge down
		v.SetFrame(100, 50, 400, 300)  // the host lays out again: the pane has not moved
	})
	time.Sleep(300 * time.Millisecond)
	onMainWait(func() { got = dthViewFrame(win, nv) })
	if !near4(want, got, 0.5) {
		t.Errorf("after the window grew by 160 pt and SetFrame(%v) again, the view is at %v (from the top left)", want, got)
	}
}

// Gio reads the style of [view window] at every draw and takes
// NSWindowStyleMaskFullSizeContentView to mean "no native decorations"
// (app/os_macos.go, updateWindowMode); its window then draws its own title
// bar, with close, minimize and maximize buttons that act on that window
// (app/window.go, decorate). In a host window with a unified title bar the
// embedded editor gets a second title bar inside it, its content is pushed
// down, and its close button closes the host. (Fyne's GLFW windows do not
// use that style today; any AppKit host with a modern title bar does.)
func TestZZReviewDisplayFullSizeContentHostGetsGioTitleBar(t *testing.T) {
	win, v, p, _, closeWin := zzrView(t, [4]float32{100, 50, 400, 300})
	defer closeWin()
	defer v.Close()
	onMainWait(func() {
		zzrFullSizeContent(win)
		v.SetFrame(100, 50, 400, 320) // a new size: frames are drawn
	})
	waitFor(2*time.Second, func() bool { s := p.snap(); return s.size.X == 400 && s.size.Y > 0 && s.size.Y != 300 })
	time.Sleep(300 * time.Millisecond)
	if s := p.snap(); s.size.Y < 319 {
		t.Errorf("in a full-size-content host window the client is given %.0fx%.0f of a 400x320 view: Gio drew its own title bar (%.0f pt) inside the embedded view", s.size.X, s.size.Y, 320-s.size.Y)
	}
}
