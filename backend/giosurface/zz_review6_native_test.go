//go:build darwin && !ios && giosurface_display

package giosurface

// Second review of the embedded view (stream D), of the fix c04aa86: the
// native half (view_darwin.m) with the stand-in window, driven without Gio
// and without a screen. The view is a real GioView subclass with no Gio
// behind it, in host windows that are never shown (zz2Fake,
// zz_review6_displayhelp_darwin.go), so these run with the screen locked.
// The build tag is only for the rig's TestMain (AppKit owns the main thread).
//
//	go test -tags giosurface_display -run TestZZReview2Native -v ./backend/giosurface

import (
	"errors"
	"testing"
	"time"
)

// zz2Attached is a fake embedded view placed at frame in a hidden 900x600
// host window, after the checks that the rig stands in for Gio faithfully:
// the view was taken, sits where it was put, and Gio's driver is answered by
// the stand-in.
func zz2Attached(t *testing.T, frame [4]float32) *zz2Fake {
	t.Helper()
	var f *zz2Fake
	var ok bool
	onMainWait(func() {
		f = newZZ2Fake(0)
		ok = f.attach()
	})
	if !ok {
		onMainWait(func() { f.end(); zz2WindowClose(f.win) })
		t.Fatalf("rig: the native half did not take the fake Gio view (Err %v)", f.v.Err())
	}
	f.v.SetFrame(frame[0], frame[1], frame[2], frame[3])
	want := [4]float64{float64(frame[0]), float64(frame[1]), float64(frame[2]), float64(frame[3])}
	var got [4]float64
	if !waitFor(2*time.Second, func() bool { onMainWait(func() { got = dthViewFrame(f.win, f.nv) }); return near4(want, got, 0.5) }) {
		t.Fatalf("rig: placed at %v, want %v", got, want)
	}
	var g [5]float64
	onMainWait(func() { g = zz2AsGio(f.nv, f.win) })
	if g[4] == 0 || g[0] != g[1] || g[0] == 0 {
		t.Fatalf("rig: Gio's driver is told scale %v (host %v), window non-nil=%v", g[0], g[1], g[4] != 0)
	}
	return f
}

func (f *zz2Fake) cleanup() {
	onMainWait(func() { f.end(); zz2WindowClose(f.win) })
}

// What the fix is for, on the rig: Gio's performClose: on [view window]
// closes the view and leaves the host's window alone. (Passes.)
func TestZZReview2NativeGioCloseEndsViewOnly(t *testing.T) {
	f := zz2Attached(t, [4]float32{100, 50, 400, 300})
	defer f.cleanup()
	onMainWait(func() { zz2GioCloses(f.nv) })
	if !waitFor(2*time.Second, func() bool { return f.v.isClosed() }) {
		t.Errorf("Gio's performClose: on the stand-in did not close the view")
	}
	var listed bool
	onMainWait(func() { listed = zz2WindowListed(f.win) })
	if !listed {
		t.Errorf("the host's window is gone")
	}
}

// The package expects a parent that goes away without closing: the record
// holds it weakly and dtvParent reports it "found gone". A host that orders
// its window out and drops it (no -close, so no willClose notification)
// deallocates the window with the editor's view still inside.
// Wanted: the process lives, the window is really freed, and the view ends
// with ErrParentClosed once the host touches it. (Passes: -[GioView window]
// adds no reference to the window beyond what -[NSView window] itself
// leaves in the pool; measured, 1 per ask for both.)
func TestZZReview2NativeParentFreedWithoutClose(t *testing.T) {
	f := zz2Attached(t, [4]float32{100, 50, 400, 300})
	f.v.Focus()
	time.Sleep(100 * time.Millisecond)
	onMainWait(func() { zz2WindowDrop(f.win) })
	for range 20 { // several turns of the main loop: pools drain
		onMainWait(func() {})
		time.Sleep(10 * time.Millisecond)
	}
	var listed bool
	var wins string
	onMainWait(func() { listed = zz2WindowListed(f.win); wins = zz2Windows() })
	f.v.SetFrame(100, 50, 420, 300) // the host touches the view: the parent is found gone
	if !waitFor(2*time.Second, func() bool { return f.v.isClosed() }) {
		t.Errorf("the parent window was dropped without -close (still listed=%v): the next SetFrame did not close the view", listed)
	} else if !errors.Is(f.v.Err(), ErrParentClosed) {
		t.Errorf("view Err = %v, want ErrParentClosed", f.v.Err())
	}
	if listed {
		t.Errorf("the host dropped its last reference to its window and it is still alive: %s", wins)
		onMainWait(func() { f.end() })
		return
	}
	onMainWait(func() { f.end() })
}

// The stand-in goes to EVERY caller in the binary, not to Gio: a host's own
// Objective-C helper, a toolkit or any cgo library that asks the editor's
// view for its window (code handling "the first responder" or "the view
// under the pointer" does) gets an object that is not an NSWindow, says it
// responds to every NSWindow selector, and answers nil/NO to all but a
// dozen. README says to use Parent instead; code that does not know the
// view is Gio's cannot.
//
// This is the documented design limit (README "What a host must not do",
// streams/D.md review 2), so the test holds the code to that documentation
// rather than failing for ever: host code gets exactly the inert stand-in
// README describes. (It asserted the opposite and failed by design, which
// made every display run red; mactriage 2026-11-21.) If the limit is ever
// lifted, this test fails and must be turned back.
func TestZZReview2NativeHostCodeGetsStandIn(t *testing.T) {
	f := zz2Attached(t, [4]float32{100, 50, 400, 300})
	defer f.cleanup()
	var r [6]bool
	onMainWait(func() { r = zz2AskWindow(f.nv, f.win) })
	if r[0] || r[1] || r[2] || r[3] || !r[4] || r[5] {
		t.Errorf("[view window] asked by the host's own Objective-C, want README's stand-in (false, false, false, false, true, false): is the host window=%v, is an NSWindow=%v, contentView non-nil=%v, firstResponder non-nil=%v, respondsTo makeFirstResponder:=%v, makeFirstResponder:view=%v",
			r[0], r[1], r[2], r[3], r[4], r[5])
	}
}

// Focus asked while the view cannot be seen. For a hidden view or one of no
// size the Go half keeps the wish and applies it when the view shows
// (View.Focus's contract). For a view the native half finds out of sight
// (placed outside the content view, or the window shrunk away from it) the
// wish is already marked applied when dtv_focus drops it: nothing brings it
// back when the view is in sight again, and nothing tells the host.
func TestZZReview2NativeFocusWhileOutOfSightIsLost(t *testing.T) {
	f := zz2Attached(t, [4]float32{500, 50, 300, 300})
	defer f.cleanup()
	fr := func() (p uintptr) { onMainWait(func() { p = zz2FirstResponder(f.win) }); return }
	f.v.Focus()
	if !waitFor(2*time.Second, func() bool { return fr() == f.nv }) {
		t.Fatalf("rig: Focus did not make the view first responder")
	}
	// The fix's own claims, checked first: the window shrinks away from the
	// view and the keyboard goes back; the view stays at its place from the
	// top left when the content view changes height.
	onMainWait(func() { zz2ContentSize(f.win, 400, 450) })
	if !waitFor(2*time.Second, func() bool { return fr() != f.nv }) {
		t.Fatalf("the window shrank to 400 pt, the view at x=500 kept the keyboard")
	}
	var got [4]float64
	onMainWait(func() { got = dthViewFrame(f.win, f.nv) })
	if want := [4]float64{500, 50, 300, 300}; !near4(want, got, 0.5) {
		t.Fatalf("after the content view changed size the view is at %v from the top left, want %v", got, want)
	}
	f.v.Focus() // the host's focus is on this pane; its layout has not caught up
	onMainWait(func() { zz2ContentSize(f.win, 900, 600) })
	f.v.SetFrame(500, 50, 300, 310)
	if !waitFor(time.Second, func() bool { return fr() == f.nv }) {
		t.Errorf("Focus() asked while the view was out of sight was dropped: back in sight the view is not first responder, and the host was not told")
	}
}

// "Gio windows that exist when a view starts waiting are marked and never
// taken": they are marked in a block queued on the main thread AFTER the
// view is announced (dtv_expect stores the id, then dispatches). Until that
// block runs, a hidden standalone Gio window that is shown (the application
// brings its own Gio window back, Gio's ActionRaise) is still taken for the
// embedded view: its view is ripped out and put into the host's window.
func TestZZReview2NativeOldGioWindowShownBeforeItIsMarked(t *testing.T) {
	var f *zz2Fake
	var oldWin, oldView uintptr
	var taken bool
	onMainWait(func() {
		oldWin, oldView = zz2GioWindow() // a standalone Gio window, hidden
		f = newZZ2Fake(0)
		f.register()
		zz2Expect(f.v)                   // View.run announces the view (any thread)
		taken = zz2Show(oldWin, oldView) // ... and the old window is shown in this turn of the main loop
	})
	defer func() {
		onMainWait(func() {
			f.end()
			zz2WindowClose(f.win)
			if !taken {
				zz2GioWindowClose(oldWin)
			}
		})
	}()
	if taken {
		t.Errorf("a standalone Gio window that existed before the view was announced was taken for it (its view moved into the host's window)")
	}
}
