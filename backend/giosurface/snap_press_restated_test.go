package giosurface

// Restated by the manager (Claude Opus 5.5, 2026-12-05) from the reviewer's
// TestZZSnapPressJudgedAgainstWhatTheScreenShowed (zz_snap_input_test.go, skipped by name in
// zz_skips_test.go). The original asked for a green picture AND a press that
// meets red with no real frame between; under the fix (on screen, Snapshot draws
// no frame of its own and waits for the view's next real one) its rig, which
// draws no real frame, gets a refusal. Same promise kept: a press after a
// Snapshot on a visible view meets what the screen showed; a picture, if one is
// given, is the new state.

// Review of View.Snapshot (t3/writepng-fresh-snapshot). The DESIGN says
// Snapshot works "hidden or not". On a view on screen, a Snapshot's frame
// runs the work queued for the next frame and lays the client out from
// it, but nothing of that reaches the screen: the screen keeps the view's
// last real paint until its next frame. A person's press drained at that
// next frame (input reaches the client before it paints, build) is then
// judged against a state the screen never showed. ui's rule (ui/shown.go):
// "An action is aimed at what the screen shows".

import (
	"image"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/somefunprojects/kaagaz/port"
)

// rsPressClient is colorClient that notes the state (its colour) its
// first press met.
type rsPressClient struct {
	*colorClient
	pressed  bool
	pressCol port.Color
}

func (c *rsPressClient) Event(h port.Host, e port.Event) {
	if p, ok := e.(port.PointerEvent); ok && p.Kind == port.PointerPress && !c.pressed {
		c.pressed, c.pressCol = true, c.col
	}
	c.colorClient.Event(h, e)
}

// realFrame is one of the view's own frames on screen: Gio hands the ops
// to its router (so presses find the view's area next time).
func rsRealFrame(r *snapRig, size image.Point, scale float32) {
	r.s.handleLocked(app.FrameEvent{
		Now: time.Now(), Size: size,
		Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale},
		Frame:  func(o *op.Ops) { r.router.Frame(o) },
		Source: r.router.Source(),
	})
}

func rsPressAfter(t *testing.T, withSnapshot bool) port.Color {
	r := newSnapRig(t, red)
	pc := &rsPressClient{colorClient: r.c}
	r.s.client = pc
	size := image.Pt(400, 200)
	r.v.SetFrame(0, 0, 200, 100)
	rsRealFrame(r, size, 2)
	rsRealFrame(r, size, 2) // the screen shows red
	r.c.setColor(green)     // work queued for the next frame (an agent's Reveal, a review reload)
	if withSnapshot {
		// On screen, Snapshot pictures the view's next real frame; this rig draws
		// none, so a refusal is the right answer here. A picture, if any, is green.
		if img, err := snap(t, r.v, 300*time.Millisecond, nil); err == nil {
			wantColor(t, img, size, green)
		}
	}
	// The person, looking at the screen (still red: no real frame since),
	// presses. Gio delivers it at the view's next frame.
	r.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(200, 100), Time: time.Second})
	rsRealFrame(r, size, 2)
	if !pc.pressed {
		t.Fatal("rig: the press never reached the client")
	}
	return pc.pressCol
}

func TestSnapRestatedPressJudgedAgainstWhatTheScreenShowed(t *testing.T) {
	skipNoGPU(t)
	if got := rsPressAfter(t, false); got != red {
		t.Fatalf("rig: with no snapshot the press met %08x, want red (the screen's state)", uint32(got))
	}
	if got := rsPressAfter(t, true); got != red {
		t.Fatalf("on a view on screen, a press after a Snapshot met state %08x the screen never showed (it showed red): the snapshot frame ran the queued work and laid out ahead of the screen", uint32(got))
	}
}
