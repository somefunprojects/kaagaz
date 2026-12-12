package giosurface

// Review round 3 (writepng-fresh-snapshot), open question 4: the
// platform's on-screen answer is asked at most every 100 ms (snapper.lastOn
// is kept that long). A pane that comes on screen just after an ask is
// taken for off screen for up to 100 ms, and Snapshot draws frames of its
// own then, ahead of the screen, though the view has meanwhile drawn a real
// frame (s.painted moved: proof that it is on screen). The press that the
// next real frame handles then meets a state the screen never showed: the
// round-1 BIG, in the 100 ms after the pane appears.
//
// The promise: on a visible pane Snapshot pictures the view's next real
// frame, never one drawn ahead of the screen. Once the view has drawn a
// real frame since Snapshot last heard "off screen", it has no reason to
// believe the old answer.

import (
	"image"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// s3Client counts the frames of Snapshot's own (its Host says
// OffscreenFrame) drawn after the test marked the pane on screen and the
// view drew a real frame.
type s3Client struct {
	*colorClient
	after atomic.Bool
	ahead atomic.Int64
}

func (c *s3Client) Frame(h port.Host, f port.FrameInfo, cv port.Canvas, s port.Shaper) {
	if o, ok := h.(interface{ OffscreenFrame() bool }); ok && o.OffscreenFrame() && c.after.Load() {
		c.ahead.Add(1)
	}
	c.colorClient.Frame(h, f, cv, s)
}

func TestZZSnap3NoOwnFrameAfterTheViewDrewOnScreen(t *testing.T) {
	r := newSnapRig(t, red)
	pc := &s3Client{colorClient: r.c}
	r.s.client = pc
	size := image.Pt(400, 200)
	r.v.SetFrame(0, 0, 200, 100)
	rsRealFrame(r, size, 2) // the pane was on screen once (its scale known), then went off
	rsRealFrame(r, size, 2)

	var on atomic.Bool // the platform's answer: off screen to begin with
	var asks atomic.Int64
	r.v.screenTest = func() bool { asks.Add(1); return on.Load() }
	var settle atomic.Bool // not settled to begin with: Snapshot tries again every tick

	type res struct {
		img *image.RGBA
		err error
	}
	done := make(chan res, 1)
	go func() {
		img, err := snap(t, r.v, 3*time.Second, func() bool { return settle.Load() })
		done <- res{img, err}
	}()

	// Just after the platform was asked (and said off screen), the pane
	// comes on screen and the view draws a real frame of the state.
	a := asks.Load()
	for end := time.Now().Add(2 * time.Second); asks.Load() == a; {
		if time.Now().After(end) {
			t.Fatal("rig: Snapshot never asked the platform")
		}
	}
	if a == 0 { // that was the first ask; wait for a re-ask, so a tick or two of own frames ran
		a = asks.Load()
		for end := time.Now().Add(2 * time.Second); asks.Load() == a; {
			if time.Now().After(end) {
				t.Fatal("rig: Snapshot never asked the platform again")
			}
		}
	}
	on.Store(true)
	rsRealFrame(r, size, 2) // on screen: the view drew a real frame
	pc.after.Store(true)
	settle.Store(true)

	// The view goes on drawing real frames (it is on screen) until Snapshot
	// answers.
	var got res
	for {
		select {
		case got = <-done:
		case <-time.After(10 * time.Millisecond):
			rsRealFrame(r, size, 2)
			continue
		}
		break
	}
	if n := pc.ahead.Load(); n > 0 {
		t.Fatalf("Snapshot drew %d frame(s) of its own after the view, on screen, drew a real one "+
			"(the platform's off-screen answer kept for up to 100 ms): ahead of the screen; result err=%v", n, got.err)
	}
	if got.err != nil {
		t.Fatalf("on screen with real frames coming: %v, want the next real frame's picture", got.err)
	}
	wantColor(t, got.img, size, red)
}
