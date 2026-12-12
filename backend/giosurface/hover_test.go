package giosurface

import (
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// Hover (R47.7): the pointer moving over the view with no button down
// reaches the client as port.PointerMove, and a frame whose only input was
// such moves paints only if the client asked for it: a still pointer, or
// one moving along a line, costs no paint; moving to another line (the
// comment button moves) costs one.
func TestHoverPaintsOnlyWhenAsked(t *testing.T) {
	v := newFocusView()
	v.ed = view.NewEditor(view.NewDocument("one\ntwo\nthree\nfour\n", buffer.Options{}), testFont)
	v.s.client = v.ed
	v.ed.OnComment = func(port.Host, view.TextView, int, int) {}
	v.config(true)
	for range 3 {
		v.frame()
	}
	v.now = v.now.Add(20 * time.Second) // past the caret's blink: no timed frames
	v.frame()
	v.frame()
	rowH := v.ed.Theme.RowHeight(v.ed.Font)
	y := func(line int) float32 { return (float32(line) + 0.5) * rowH }
	move := func(x, yy float32) int {
		before := v.s.painted
		v.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(x, yy), Time: time.Second})
		v.frame()
		return v.s.painted - before
	}
	if n := move(200, y(1)); n != 1 {
		t.Fatalf("hover onto line 2: %d paints, want 1 (the button shows)", n)
	}
	if l, _, _, ok := v.ed.CommentButton(); !ok || l != 1 {
		t.Fatalf("button on line %d (%v), want 1", l, ok)
	}
	for _, x := range []float32{200, 200, 120, 260} {
		if n := move(x, y(1)); n != 0 {
			t.Errorf("a move along line 2 to x=%v painted %d times", x, n)
		}
	}
	if n := move(200, y(2)); n != 1 {
		t.Errorf("onto line 3: %d paints, want 1", n)
	}
	// with no input at all, no paint either (nothing asked)
	before := v.s.painted
	v.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(201, y(2)), Time: 2 * time.Second})
	v.frame()
	v.frame()
	if n := v.s.painted - before; n != 0 {
		t.Errorf("a still pointer: %d paints", n)
	}
	// a non-hover input paints as before
	before = v.s.painted
	v.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(200, y(0)), Time: 3 * time.Second})
	v.frame()
	if v.s.painted == before {
		t.Error("a press did not paint")
	}
}
