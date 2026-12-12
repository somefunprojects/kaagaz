package giosurface

import (
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// Two editor views in one host window (notes/design/11-*.md, "Spike
// 2026-11-20"), offscreen: each view is its own Gio window with its own
// router, and the platform tells each whether it is first responder through
// app.ConfigEvent. Only the view with the keyboard may believe it has it.

type focusView struct {
	ed     *view.Editor
	s      *surface
	router *input.Router
	ops    op.Ops
	now    time.Time
	plat   bool // what the platform last said (app.Window's decorations.Config.Focused)
}

func newFocusView() *focusView {
	v := &focusView{now: time.Unix(1_700_000_000, 0), router: new(input.Router)}
	v.ed = view.NewEditor(view.NewDocument("hello\n", buffer.Options{}), testFont)
	v.s = &surface{client: v.ed, renderer: newRenderer(false)}
	return v
}

// config is what Gio's window does with a ConfigEvent: the surface's loop
// sees it, and on a change of Focused the window queues a key.FocusEvent.
func (v *focusView) config(focused bool) {
	v.s.setPlatformFocus(focused)
	if focused != v.plat {
		v.plat = focused
		v.router.Queue(key.FocusEvent{Focus: focused})
	}
}

func (v *focusView) frame() {
	v.now = v.now.Add(16 * time.Millisecond)
	v.ops.Reset()
	gtx := layout.Context{Ops: &v.ops, Now: v.now, Source: v.router.Source(),
		Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(rigSize)}
	v.s.build(gtx, v.now, rigSize)
	v.router.Frame(&v.ops)
}

func TestFocusOnlyTheFirstResponderView(t *testing.T) {
	a, b := newFocusView(), newFocusView()
	// Start: A is first responder of the key window; B is not.
	a.config(true)
	b.config(false)
	for range 3 {
		a.frame()
		b.frame()
	}
	if !a.ed.Focused() || b.ed.Focused() {
		t.Fatalf("at start: A focused %v, B focused %v; want only A", a.ed.Focused(), b.ed.Focused())
	}
	// A click into B: A resigns, B becomes first responder.
	a.config(false)
	b.config(true)
	for range 2 {
		a.frame()
		b.frame()
	}
	if a.ed.Focused() || !b.ed.Focused() {
		t.Errorf("after focus moved to B: A focused %v, B focused %v", a.ed.Focused(), b.ed.Focused())
	}
	// The host takes the keyboard (a click on a host widget): neither.
	b.config(false)
	a.frame()
	b.frame()
	if a.ed.Focused() || b.ed.Focused() {
		t.Errorf("host has the keyboard: A focused %v, B focused %v", a.ed.Focused(), b.ed.Focused())
	}
	// Back into A.
	a.config(true)
	a.frame()
	b.frame()
	if !a.ed.Focused() || b.ed.Focused() {
		t.Errorf("back into A: A focused %v, B focused %v", a.ed.Focused(), b.ed.Focused())
	}
}

// A view that never hears from the platform (a standalone window before
// its first ConfigEvent, the test rigs) is focused by its first frame.
func TestFocusWithoutPlatformWord(t *testing.T) {
	v := newFocusView()
	v.frame()
	v.frame()
	if !v.ed.Focused() {
		t.Error("not focused after two frames")
	}
}
