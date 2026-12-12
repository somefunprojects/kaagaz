package giosurface

import (
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

// Review of the embedded view (stream D), pure Go part. Each test here
// fails for one defect; see the commit message for the list.

// A press whose release never arrives must not leave the surface asking for
// a frame at every display refresh. In a host window that happens whenever
// the view loses the keyboard while a button is down (the click made the
// host call Blur or SetHidden, the window resigned key): Gio's window then
// queues pointer.Cancel (app/window.go, ConfigEvent, Focused false) and
// drops the pointer, so the Release is never delivered. surface.buttonDown
// stays set and build() executes op.InvalidateCmd in every frame from then
// on: the display link never stops, a hidden or idle editor redraws at
// 60-120 Hz until the next click inside it.
func TestZZReviewPressCancelledByFocusLossStopsFrames(t *testing.T) {
	v := newFocusView()
	v.config(true)
	v.frame()
	v.frame()
	at := f32.Pt(30, 30)
	v.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at, Time: time.Second})
	v.frame()
	if !v.s.buttonDown {
		t.Fatal("rig: the press did not reach the surface")
	}
	// The view loses the keyboard: what Gio's window queues.
	v.s.setPlatformFocus(false)
	v.plat = false
	v.router.Queue(pointer.Event{Kind: pointer.Cancel})
	v.router.Queue(key.FocusEvent{Focus: false})
	v.frame()
	// The button goes up; with the pointer cancelled Gio may or may not
	// deliver it.
	v.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at, Time: 2 * time.Second})
	v.frame()
	// Long after the last input: no frame may be asked for at once.
	v.now = v.now.Add(10 * time.Second)
	// As Gio's window does, ask the router after every frame.
	var wake time.Time
	var asked bool
	for range 6 {
		v.frame()
		wake, asked = v.router.WakeupTime()
	}
	if asked && !wake.After(v.now) {
		t.Errorf("10 s after a cancelled press the surface still asks for a frame at once (buttonDown=%v): it animates for ever", v.s.buttonDown)
	}
}

// README, "Placing": "hide or shrink the view while the host shows an
// overlay". A view shrunk to nothing (a collapsed split pane, or the README's
// own advice for an overlay) is as invisible as a hidden one, but it keeps
// first responder: every key the user types for the host's dialog goes into
// an editor nobody can see. Gio draws no frame for an empty view, so those
// keys also sit in its queue and are all applied when the view gets a size
// again. An empty frame must give the keyboard back as SetHidden(true) does.
func TestZZReviewEmptyFrameGivesKeyboardBack(t *testing.T) {
	for _, r := range []viewRect{{0, 0, 0, 0}, {10, 10, 0, 300}, {10, 10, 300, 0}} {
		v, n, _ := testView(ViewOptions{}, true)
		v.captured()
		v.SetFrame(10, 10, 300, 300)
		v.Focus()
		n.take()
		v.SetFrame(r.x, r.y, r.w, r.h)
		gaveBack := false
		for _, o := range n.take() {
			if o.kind == opHide || o.kind == opBlur {
				gaveBack = true
			}
		}
		if !gaveBack {
			t.Errorf("SetFrame(%v) on the view that has the keyboard: neither hidden nor blurred; an invisible editor keeps first responder", r)
		}
	}
}
