package giosurface

// Snapshot of a view on screen: it never draws a frame of its own there
// (one would run the work queued for the next frame and lay out a state
// the screen never showed); it asks the view for a frame and pictures that
// frame's paint. And the choice between the two paths as the view's
// visibility changes while Snapshot waits.

import (
	"context"
	"errors"
	"image"
	"image/color"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/somefunprojects/kaagaz/port"
)

// realFrame is one of the view's own frames on screen, its ops handed to
// the router (so a press finds the view's area at the next).
func (r *snapRig) realFrame(size image.Point, scale float32) {
	r.s.handleLocked(app.FrameEvent{
		Now: time.Now(), Size: size,
		Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale},
		Frame:  func(o *op.Ops) { r.router.Frame(o) },
		Source: r.router.Source(),
	})
}

// pressClient is colorClient noting the state (colour) its first press met.
type pressClient struct {
	*colorClient
	pressed  atomic.Bool
	pressCol port.Color
}

func (c *pressClient) Event(h port.Host, e port.Event) {
	if p, ok := e.(port.PointerEvent); ok && p.Kind == port.PointerPress && !c.pressed.Load() {
		c.pressCol = c.col
		c.pressed.Store(true)
	}
	c.colorClient.Event(h, e)
}

type snapResult struct {
	img *image.RGBA
	err error
}

func snapAsync(v *View, d time.Duration, settled func() bool) <-chan snapResult {
	ch := make(chan snapResult, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), d)
		defer cancel()
		img, err := v.Snapshot(ctx, settled)
		ch <- snapResult{img, err}
	}()
	return ch
}

// On screen: Snapshot runs no frame of its own and returns nothing until
// the view's next real frame; a person's press delivered at that frame
// meets the state the screen showed (red), and the picture is that
// frame's paint (green: the queued work ran in it, as on screen).
func TestSnapshotOnScreenPicturesTheRealFrame(t *testing.T) {
	skipNoGPU(t)
	r := newSnapRig(t, red)
	pc := &pressClient{colorClient: r.c}
	r.s.client = pc
	size := image.Pt(400, 200)
	r.v.SetFrame(0, 0, 200, 100)
	r.realFrame(size, 2)
	r.realFrame(size, 2) // the screen shows red
	r.c.setColor(green)  // work queued for the next frame
	frames := r.c.frames.Load()
	res := snapAsync(r.v, 5*time.Second, nil)
	time.Sleep(150 * time.Millisecond)
	select {
	case got := <-res:
		t.Fatalf("Snapshot returned before the view drew a frame: %v", got.err)
	default:
	}
	if n := r.c.frames.Load(); n != frames {
		t.Fatalf("Snapshot of a view on screen ran %d frames of the client's", n-frames)
	}
	if !r.s.asked.Load() {
		t.Fatal("Snapshot did not ask the view for a frame")
	}
	// The person presses, looking at red; Gio delivers it at the frame.
	r.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(200, 100), Time: time.Second})
	r.realFrame(size, 2)
	var got snapResult
	select {
	case got = <-res:
	case <-time.After(5 * time.Second):
		t.Fatal("Snapshot did not return after the view's frame")
	}
	if got.err != nil {
		t.Fatal(got.err)
	}
	if !pc.pressed.Load() {
		t.Fatal("rig: the press never reached the client")
	}
	if pc.pressCol != red {
		t.Fatalf("the press met %08x, want red (what the screen showed)", uint32(pc.pressCol))
	}
	wantColor(t, got.img, size, green)
	if n := r.c.frames.Load(); n != frames+1 {
		t.Errorf("client frames %d -> %d, want the view's one", frames, n)
	}
}

// On screen and no frame comes (a platform that says on screen wrongly,
// or a stuck view): an error at ctx, no frame of its own, no picture.
func TestSnapshotOnScreenNoFrame(t *testing.T) {
	skipNoGPU(t)
	r := newSnapRig(t, red)
	r.v.SetFrame(0, 0, 100, 100)
	r.realFrame(image.Pt(200, 200), 2)
	r.c.setColor(green)
	frames := r.c.frames.Load()
	img, err := snap(t, r.v, 300*time.Millisecond, nil)
	if !errors.Is(err, ErrSnapshotNoFrame) || img != nil {
		t.Fatalf("%v (picture %v), want ErrSnapshotNoFrame", err, img != nil)
	}
	if n := r.c.frames.Load(); n != frames {
		t.Errorf("ran %d frames of its own", n-frames)
	}
	// A view that paints but never settles: unsettled, not "no frame".
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
				r.realFrame(image.Pt(200, 200), 2)
			}
		}
	}()
	_, err = snap(t, r.v, 300*time.Millisecond, func() bool { return false })
	close(stop)
	<-done
	if !errors.Is(err, ErrSnapshotUnsettled) {
		t.Fatalf("never settled: %v, want ErrSnapshotUnsettled", err)
	}
}

// On screen, settled says no at first: the picture is of a later real
// frame, after which it said yes.
func TestSnapshotOnScreenWaitsForSettled(t *testing.T) {
	skipNoGPU(t)
	r := newSnapRig(t, red)
	r.v.SetFrame(0, 0, 100, 100)
	r.realFrame(image.Pt(200, 200), 2)
	var n atomic.Int64
	res := snapAsync(r.v, 5*time.Second, func() bool {
		switch n.Add(1) {
		case 1:
			r.c.setColor(green) // a change the next frame shows
			return false
		default:
			return true
		}
	})
	var got snapResult
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
		r.realFrame(image.Pt(200, 200), 2)
		select {
		case got = <-res:
		case <-time.After(10 * time.Millisecond):
			continue
		}
		break
	}
	if got.err != nil || got.img == nil {
		t.Fatalf("%v", got.err)
	}
	wantColor(t, got.img, image.Pt(200, 200), green)
}

// The view goes off screen while Snapshot waits for its frame (the host
// window minimised, ordered out): no frame will come, so Snapshot draws
// its own, within the recheck (screenRecheck).
func TestSnapshotGoesOffScreenWhileWaiting(t *testing.T) {
	skipNoGPU(t)
	r := newSnapRig(t, red)
	var on atomic.Bool
	on.Store(true)
	r.v.screenTest = on.Load
	r.v.SetFrame(0, 0, 100, 100)
	r.realFrame(image.Pt(200, 200), 2)
	r.c.setColor(green)
	t0 := time.Now()
	res := snapAsync(r.v, 5*time.Second, nil)
	time.Sleep(50 * time.Millisecond)
	on.Store(false)
	got := <-res
	if got.err != nil {
		t.Fatal(got.err)
	}
	wantColor(t, got.img, image.Pt(200, 200), green)
	if d := time.Since(t0); d > time.Second {
		t.Errorf("took %v", d)
	}
}

// The view comes on screen while Snapshot tries frames of its own (the
// client not settled yet): once the platform is asked again (within
// screenRecheck) it waits for a real frame and draws no more of its own.
func TestSnapshotComesOnScreenWhileTrying(t *testing.T) {
	skipNoGPU(t)
	r := newSnapRig(t, red)
	var on atomic.Bool
	r.v.screenTest = on.Load
	r.v.SetFrame(0, 0, 100, 100)
	r.realFrame(image.Pt(200, 200), 2)
	var own atomic.Int64
	var onAt atomic.Int64
	res := snapAsync(r.v, 5*time.Second, func() bool {
		if !on.Load() {
			if own.Add(1) == 2 {
				onAt.Store(time.Now().UnixNano())
				on.Store(true)
				r.c.setColor(green)
			}
			return false
		}
		// an own frame within screenRecheck of coming on screen (the platform
		// not asked again yet) is the gap DECISIONS names: not settled here
		return time.Since(time.Unix(0, onAt.Load())) > screenRecheck+50*time.Millisecond
	})
	time.Sleep(300 * time.Millisecond) // seen at the next ask (screenRecheck)
	frames := r.c.frames.Load()
	time.Sleep(150 * time.Millisecond)
	if n := r.c.frames.Load(); n != frames {
		t.Fatalf("on screen now, yet %d more frames of its own", n-frames)
	}
	select {
	case got := <-res:
		t.Fatalf("returned with no real frame: %v", got.err)
	default:
	}
	r.realFrame(image.Pt(200, 200), 2)
	got := <-res
	if got.err != nil {
		t.Fatal(got.err)
	}
	wantColor(t, got.img, image.Pt(200, 200), green)
}

// Where the client paints nothing, the picture is the opaque white Gio's
// window clears to, on both paths, never transparent.
func TestSnapshotUnpaintedIsWhite(t *testing.T) {
	skipNoGPU(t)
	white := color.RGBA{0xff, 0xff, 0xff, 0xff}
	for _, off := range []bool{false, true} {
		r := newSnapRig(t, 0) // fills with transparent
		r.c.bare.Store(true)  // and the editor draws nothing: nothing painted
		if off {
			r.offScreen()
		}
		r.v.SetFrame(0, 0, 50, 40)
		r.realFrame(image.Pt(100, 80), 2)
		res := snapAsync(r.v, 5*time.Second, nil)
		var got snapResult
		for waiting := true; waiting; {
			select {
			case got = <-res:
				waiting = false
			case <-time.After(10 * time.Millisecond):
				if !off {
					r.realFrame(image.Pt(100, 80), 2)
				}
			}
		}
		if got.err != nil {
			t.Fatal(got.err)
		}
		for _, p := range []image.Point{{0, 0}, {50, 40}, {99, 79}} {
			if c := got.img.RGBAAt(p.X, p.Y); c != white {
				t.Errorf("off screen %v: pixel %v is %v, want opaque white", off, p, c)
			}
		}
	}
}

// On screen, called on the main thread (the host's UI thread on macOS),
// whose frames need that thread: it never waits for one and never gives
// the last paint, changed since or not: ErrSnapshotMainThread at once, no
// frame of its own; the press at the next real frame meets what the
// screen showed. Off screen it draws its own frame there.
func TestSnapshotOnScreenOnMainThread(t *testing.T) {
	skipNoGPU(t)
	r := newSnapRig(t, red)
	r.v.onMain = func() bool { return true }
	pc := &pressClient{colorClient: r.c}
	r.s.client = pc
	size := image.Pt(200, 120)
	r.v.SetFrame(0, 0, 100, 60)
	r.realFrame(size, 2)
	frames := r.c.frames.Load()
	for _, change := range []bool{false, true} {
		if change {
			r.c.setColor(green)
		}
		t0 := time.Now()
		if img, err := snap(t, r.v, 5*time.Second, nil); !errors.Is(err, ErrSnapshotMainThread) || img != nil {
			t.Fatalf("change %v: %v (picture %v), want ErrSnapshotMainThread", change, err, img != nil)
		}
		if d := time.Since(t0); d > 500*time.Millisecond {
			t.Errorf("waited %v on the main thread", d)
		}
	}
	if n := r.c.frames.Load(); n != frames {
		t.Fatalf("ran %d frames of its own", n-frames)
	}
	r.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(100, 60), Time: time.Second})
	r.realFrame(size, 2)
	if !pc.pressed.Load() || pc.pressCol != red {
		t.Fatalf("press met %08x (pressed %v), want red", uint32(pc.pressCol), pc.pressed.Load())
	}
	r.c.setColor(blue)
	r.offScreen()
	img, err := snap(t, r.v, 5*time.Second, nil)
	if err != nil {
		t.Fatalf("off screen, main thread: %v", err)
	}
	wantColor(t, img, size, blue)
}

// The platform is asked at most every screenRecheck (each ask is a trip to
// the main thread), however fast Snapshot tries: here an own-frame
// Snapshot that never settles, trying every 5 ms for 600 ms.
func TestSnapshotScreenAskThrottled(t *testing.T) {
	skipNoGPU(t)
	r := newSnapRig(t, red)
	var asks atomic.Int64
	r.v.screenTest = func() bool { asks.Add(1); return false }
	r.v.SetFrame(0, 0, 50, 50)
	r.realFrame(image.Pt(100, 100), 2)
	var tries atomic.Int64
	_, err := snap(t, r.v, 600*time.Millisecond, func() bool { tries.Add(1); return false })
	if !errors.Is(err, ErrSnapshotUnsettled) {
		t.Fatalf("%v, want ErrSnapshotUnsettled", err)
	}
	if n := asks.Load(); n > 8 || tries.Load() < 20 {
		t.Fatalf("%d asks of the platform in %d tries over 600 ms: want at most one per %v", n, tries.Load(), screenRecheck)
	}
	t.Logf("%d asks, %d tries", asks.Load(), tries.Load())
}

// screenFake is a platform view that can tell whether it is on screen.
type screenFake struct{ nopNative }

func (screenFake) onScreen() bool { return true }

// The main thread does not answer whether the view is on screen (busy, or
// stuck) before ctx ends: ErrSnapshotUnsettled saying so, so a host can
// tell it from an editor still changing; no frame drawn.
func TestSnapshotMainThreadDoesNotAnswer(t *testing.T) {
	skipNoGPU(t)
	r := newSnapRig(t, red)
	r.v.native = screenFake{}
	r.v.post = func(func()) {} // never runs
	r.v.SetFrame(0, 0, 50, 50)
	r.realFrame(image.Pt(100, 100), 2)
	frames := r.c.frames.Load()
	_, err := snap(t, r.v, 200*time.Millisecond, nil)
	if !errors.Is(err, ErrSnapshotUnsettled) || !strings.Contains(err.Error(), "main thread did not answer") {
		t.Fatalf("%v, want ErrSnapshotUnsettled saying the main thread did not answer", err)
	}
	if n := r.c.frames.Load(); n != frames {
		t.Errorf("ran %d frames", n-frames)
	}
}
