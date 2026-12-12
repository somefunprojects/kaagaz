package giosurface

import "testing"

// Rev15: OnFocus reads the platform's truth, but only when a trigger asks.
// On macOS the trigger for "this view resigned first responder" is Gio's
// focus word (surface.onFocus), which fires only when the surface's own
// composite (keyFocus && !platBlurred && hostKey) changes. Before the
// view's first frame after a gain (keyFocus not yet granted, or the gain not
// yet told to the client), that composite is false: a resign then changes
// nothing in it, so no trigger, so no read. A sibling view taking the
// keyboard triggers only itself (pressed / its own apply); nothing reads
// this view again. The host keeps being told this view has the keyboard
// while AppKit gave it to another: two views both "own" the keyboard, the
// spike's startup failure again, now at the host. The fake AppKit in
// zz_dtruth calls focusMoved on every steal unconditionally, so it cannot
// see this.
//
// Wiring as in view_darwin.go run(): s.onFocus = v.focusMoved,
// s.hostKey = v.hostKey.Load, s.platBlurred = true. The resign is what
// surface.handle does for app.ConfigEvent{Focused:false} (minus the
// Invalidate, which needs a real window).
func TestDRev15ResignBeforeFirstFrameNeverRead(t *testing.T) {
	var told []bool
	v, p, m := truthView(t, true, func(has bool, c FocusCause) { told = append(told, has) })
	s := &surface{client: &focusClient{}, platBlurred: true, hostKey: v.hostKey.Load,
		onFocus: v.focusMoved}

	// The parent window is key (keyChanged).
	v.hostKey.Store(true)
	p.setKey(true)
	drain(m)

	// Host: Focus. AppKit makes the view first responder at once; Gio hears
	// becomeFirstResponder (ConfigEvent Focused) and asks for a frame that
	// has not come yet.
	v.Focus()
	s.setPlatformFocus(true)
	if s.toldFocus {
		s.tellFocus()
	}
	drain(m)
	if !v.Focused() {
		t.Fatalf("after Focus in a key window: Focused false, told %v", told)
	}

	// Before this view's first frame, the host focuses a sibling view in
	// the same window (its own apply, its own settle): AppKit moves first
	// responder there; this view's Gio hears resignFirstResponder.
	p.first = false
	s.setPlatformFocus(false)
	if s.toldFocus {
		s.tellFocus()
	}
	// The view's next frame: Gio's key focus is granted now, but the
	// platform says blurred: the composite stays false, still no trigger.
	s.keyFocus = true
	s.tellFocus()
	drain(m)

	if p.owning() {
		t.Fatal("test setup: platform should not own")
	}
	if v.Focused() {
		t.Errorf("AppKit gave the keyboard to a sibling; host still told this view has it (told %v): no trigger reached settle", told)
	}
}
