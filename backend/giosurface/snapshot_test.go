package giosurface

// View.Snapshot without a window: a View with no native half (newView) and
// a surface made by hand, as the view's goroutine makes it, rasterised by
// Gio's headless GPU target. The view's own frames are handleLocked calls
// with a FrameEvent, what the loop makes of each Gio event.

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/io/input"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// colorClient is the real editor with its whole area filled, after it
// drew, by the colour of its state: a picture says which state it shows.
// Work queued with do runs at the top of the next frame, as embed's does.
type colorClient struct {
	*view.Editor
	mu      sync.Mutex
	col     port.Color
	jobs    []func()
	wake    func()
	frames  atomic.Int64
	inv     atomic.Bool // Invalidate at every frame (never settles)
	inside  atomic.Int32
	overlap atomic.Bool // two calls into the client at once
	bare    atomic.Bool // the editor does not draw: only the fill
}

func newColorClient(c port.Color) *colorClient {
	ed := view.NewEditor(view.NewDocument("snapshot\n", buffer.Options{}), testFont)
	return &colorClient{Editor: ed, col: c}
}

func (c *colorClient) enter() func() {
	if c.inside.Add(1) != 1 {
		c.overlap.Store(true)
	}
	return func() { c.inside.Add(-1) }
}

func (c *colorClient) SetWake(w func()) { c.wake = w; c.Editor.SetWake(w) }

func (c *colorClient) Event(h port.Host, e port.Event) {
	defer c.enter()()
	c.Editor.Event(h, e)
}

func (c *colorClient) Frame(h port.Host, f port.FrameInfo, cv port.Canvas, s port.Shaper) {
	defer c.enter()()
	c.mu.Lock()
	jobs := c.jobs
	c.jobs = nil
	c.mu.Unlock()
	for _, j := range jobs {
		j()
	}
	if !c.bare.Load() {
		c.Editor.Frame(h, f, cv, s)
	}
	cv.Fill(port.Rect{Max: f.Size}, c.col)
	c.frames.Add(1)
	if c.inv.Load() {
		h.Invalidate()
	}
}

func (c *colorClient) do(j func()) {
	c.mu.Lock()
	c.jobs = append(c.jobs, j)
	c.mu.Unlock()
	if c.wake != nil {
		c.wake()
	}
}

func (c *colorClient) setColor(col port.Color) { c.do(func() { c.col = col }) }

// snapRig is a view with no native half and its surface.
type snapRig struct {
	v      *View
	s      *surface
	c      *colorClient
	router input.Router
}

func newSnapRig(t *testing.T, col port.Color) *snapRig {
	t.Helper()
	r := &snapRig{c: newColorClient(col)}
	r.v = newView(ViewOptions{})
	// a Window never opened: its Invalidate (a caret blink's timer) does nothing
	r.s = &surface{w: new(app.Window), client: r.c, renderer: newRenderer(false), report: r.v.panicked}
	stop := r.s.startWaker(func() {}) // no window: a wake asks nothing of Gio
	t.Cleanup(stop)
	r.c.SetWake(r.s.wakeUp)
	r.v.surf.Store(r.s)
	return r
}

// offScreen: the platform says the view draws no frames (a host window
// ordered out, minimised or covered): Snapshot draws a frame of its own.
// A rig left alone has no platform, taken as on screen.
func (r *snapRig) offScreen() *snapRig {
	r.v.screenTest = func() bool { return false }
	return r
}

// paint is one of the view's own frames, at size px and scale.
func (r *snapRig) paint(size image.Point, scale float32) {
	r.s.handleLocked(app.FrameEvent{
		Now: time.Now(), Size: size,
		Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale},
		Frame:  func(*op.Ops) {},
		Source: r.router.Source(),
	})
}

func snap(t *testing.T, v *View, d time.Duration, settled func() bool) (*image.RGBA, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	return v.Snapshot(ctx, settled)
}

func rgbaOf(c port.Color) color.RGBA {
	return color.RGBA{R: uint8(c >> 24), G: uint8(c >> 16), B: uint8(c >> 8), A: uint8(c)}
}

// wantColor: the picture is size and its middle pixel is c.
func wantColor(t *testing.T, img *image.RGBA, size image.Point, c port.Color) {
	t.Helper()
	if img == nil {
		t.Fatalf("no picture")
	}
	if img.Bounds().Size() != size {
		t.Fatalf("picture %v, want %v", img.Bounds().Size(), size)
	}
	if got, want := img.RGBAAt(size.X/2, size.Y/2), rgbaOf(c); got != want {
		t.Fatalf("middle pixel %v, want %v (an old state?)", got, want)
	}
}

const (
	red   = port.Color(0xff0000ff)
	green = port.Color(0x00ff00ff)
	blue  = port.Color(0x0000ffff)
)

func skipNoGPU(t *testing.T) {
	t.Helper()
	o, err := NewOffscreen(newColorClient(red), OffscreenOptions{Width: 10, Height: 10, Scale: 1})
	if err != nil {
		t.Skipf("no offscreen GPU target: %v", err)
	}
	o.Release()
}

// A state change with no frame of the view's after it (a hidden view draws
// none): the picture shows it, the work queued for the next frame ran, and
// the view's next frame paints anew instead of replaying the older paint.
func TestSnapshotShowsStateNoFrameSaw(t *testing.T) {
	skipNoGPU(t)
	r := newSnapRig(t, red).offScreen()
	r.v.SetFrame(0, 0, 200, 100)
	r.paint(image.Pt(400, 200), 2)
	r.c.setColor(green) // queued for the next frame; no frame comes
	img, err := snap(t, r.v, 5*time.Second, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantColor(t, img, image.Pt(400, 200), green)
	if r.c.col != green {
		t.Errorf("the queued work did not run")
	}
	// With nothing asked since the view's last paint, a snapshot still
	// makes the next frame paint: the state may have moved in its frame.
	r.paint(image.Pt(400, 200), 2)
	if r.s.asked.Load() {
		t.Fatal("rig: a frame is asked for already")
	}
	painted := r.s.painted
	if _, err := snap(t, r.v, 5*time.Second, nil); err != nil {
		t.Fatal(err)
	}
	r.paint(image.Pt(400, 200), 2)
	if r.s.painted != painted+1 {
		t.Errorf("the frame after a snapshot replayed the paint from before it (painted %d -> %d)", painted, r.s.painted)
	}
}

// Never drawn: the size is the frame's at SetScale's or the parent's scale;
// with neither, or no frame, it is an error, not a guess.
func TestSnapshotNeverPainted(t *testing.T) {
	skipNoGPU(t)
	r := newSnapRig(t, red).offScreen()
	if _, err := snap(t, r.v, time.Second, nil); !errors.Is(err, ErrSnapshotNoSize) {
		t.Fatalf("no frame, no scale: %v, want ErrSnapshotNoSize", err)
	}
	r.v.SetFrame(0, 0, 120, 80)
	if _, err := snap(t, r.v, time.Second, nil); !errors.Is(err, ErrSnapshotNoSize) {
		t.Fatalf("no scale: %v, want ErrSnapshotNoSize", err)
	}
	r.v.nativeScale.Store(math.Float32bits(2))
	img, err := snap(t, r.v, 5*time.Second, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantColor(t, img, image.Pt(240, 160), red)
	r.v.SetScale(1) // the host's word wins over the parent's
	img, err = snap(t, r.v, 5*time.Second, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantColor(t, img, image.Pt(120, 80), red)
}

// Zero size: an empty frame and no paint is refused.
func TestSnapshotZeroSize(t *testing.T) {
	skipNoGPU(t)
	r := newSnapRig(t, red).offScreen()
	r.v.nativeScale.Store(math.Float32bits(2))
	r.v.SetFrame(0, 0, 0, 50)
	if _, err := snap(t, r.v, time.Second, nil); !errors.Is(err, ErrSnapshotNoSize) {
		t.Fatalf("%v, want ErrSnapshotNoSize", err)
	}
}

// Very large: refused before any memory is taken.
func TestSnapshotTooBig(t *testing.T) {
	skipNoGPU(t)
	r := newSnapRig(t, red).offScreen()
	r.v.SetFrame(0, 0, 5000, 100)
	r.paint(image.Pt(10000, 200), 2)
	_, err := snap(t, r.v, time.Second, nil)
	if !errors.Is(err, ErrSnapshotTooBig) {
		t.Fatalf("%v, want ErrSnapshotTooBig", err)
	}
}

// Scale 1 and 2: the picture is in device pixels at the scale drawn.
func TestSnapshotScale(t *testing.T) {
	skipNoGPU(t)
	for _, sc := range []float32{1, 2} {
		r := newSnapRig(t, blue).offScreen()
		r.v.SetFrame(0, 0, 150, 90)
		r.paint(image.Pt(int(150*sc), int(90*sc)), sc)
		img, err := snap(t, r.v, 5*time.Second, nil)
		if err != nil {
			t.Fatal(err)
		}
		wantColor(t, img, image.Pt(int(150*sc), int(90*sc)), blue)
	}
}

// After Close, and on a view that ended: an error at once, never a wait.
func TestSnapshotAfterClose(t *testing.T) {
	r := newSnapRig(t, red)
	r.v.SetFrame(0, 0, 100, 100)
	r.paint(image.Pt(200, 200), 2)
	r.v.Close()
	t0 := time.Now()
	if _, err := snap(t, r.v, 10*time.Second, nil); !errors.Is(err, ErrSnapshotClosed) {
		t.Fatalf("%v, want ErrSnapshotClosed", err)
	}
	if d := time.Since(t0); d > time.Second {
		t.Errorf("took %v", d)
	}
	ended := newSnapRig(t, red)
	ended.v.SetFrame(0, 0, 100, 100)
	ended.s.ended = true // the loop returned
	if _, err := snap(t, ended.v, 10*time.Second, nil); !errors.Is(err, ErrSnapshotClosed) {
		t.Fatalf("ended loop: %v, want ErrSnapshotClosed", err)
	}
	done := newView(ViewOptions{})
	done.finish(ErrNoParent)
	t0 = time.Now()
	if _, err := snap(t, done, 10*time.Second, nil); !errors.Is(err, ErrSnapshotClosed) {
		t.Fatalf("a view that never was: %v, want ErrSnapshotClosed", err)
	}
	if d := time.Since(t0); d > time.Second {
		t.Errorf("took %v", d)
	}
}

// Before the view's goroutine made its surface: bounded by ctx.
func TestSnapshotBeforeView(t *testing.T) {
	v := newView(ViewOptions{})
	t0 := time.Now()
	_, err := snap(t, v, 200*time.Millisecond, nil)
	if !errors.Is(err, ErrSnapshotNoView) {
		t.Fatalf("%v, want ErrSnapshotNoView", err)
	}
	if d := time.Since(t0); d > 2*time.Second {
		t.Errorf("took %v", d)
	}
	// Close while it waits: it returns then.
	go func() { time.Sleep(50 * time.Millisecond); v.Close() }()
	t0 = time.Now()
	if _, err := snap(t, v, 10*time.Second, nil); !errors.Is(err, ErrSnapshotClosed) {
		t.Fatalf("closed while waiting for the view: %v, want ErrSnapshotClosed", err)
	}
	if d := time.Since(t0); d > 2*time.Second {
		t.Errorf("took %v after Close", d)
	}
}

// Never settled: a client that asks for a frame at every frame, or a
// settled that says no, ends in ErrSnapshotUnsettled at ctx, not a picture.
func TestSnapshotUnsettled(t *testing.T) {
	skipNoGPU(t)
	r := newSnapRig(t, red).offScreen()
	r.v.SetFrame(0, 0, 100, 100)
	r.paint(image.Pt(200, 200), 2)
	r.c.inv.Store(true)
	if img, err := snap(t, r.v, 300*time.Millisecond, nil); !errors.Is(err, ErrSnapshotUnsettled) || img != nil {
		t.Fatalf("invalidating client: %v (picture %v), want ErrSnapshotUnsettled", err, img != nil)
	}
	r.c.inv.Store(false)
	if _, err := snap(t, r.v, 300*time.Millisecond, func() bool { return false }); !errors.Is(err, ErrSnapshotUnsettled) {
		t.Fatalf("settled false: %v, want ErrSnapshotUnsettled", err)
	}
	// settled turns true after a few tries: the picture is from then.
	n := 0
	img, err := snap(t, r.v, 5*time.Second, func() bool {
		n++
		if n == 3 {
			r.c.setColor(green) // a change seen by the try that says no
			return false
		}
		return n > 3
	})
	if err != nil {
		t.Fatal(err)
	}
	wantColor(t, img, image.Pt(200, 200), green)
}

// A wake that lands while the snapshot's frame runs (the end of work off
// the UI goroutine): that frame is not the one pictured.
func TestSnapshotWakeDuringFrame(t *testing.T) {
	skipNoGPU(t)
	r := newSnapRig(t, red).offScreen()
	r.v.SetFrame(0, 0, 100, 100)
	r.paint(image.Pt(200, 200), 2)
	r.c.do(func() {
		// work that finishes off the goroutine and lands at the next frame
		go func() { r.c.setColor(green) }()
		time.Sleep(20 * time.Millisecond)
	})
	img, err := snap(t, r.v, 5*time.Second, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantColor(t, img, image.Pt(200, 200), green)
}

// Captures racing the view's frames, and two captures at once: no call into
// the client beside another, every picture one whole state, and the view's
// frames keep coming while captures run.
func TestSnapshotRacesPaint(t *testing.T) {
	skipNoGPU(t)
	t.Run("on screen", func(t *testing.T) { snapRacesPaint(t, newSnapRig(t, red)) })
	t.Run("own frames", func(t *testing.T) { snapRacesPaint(t, newSnapRig(t, red).offScreen()) })
}

func snapRacesPaint(t *testing.T, r *snapRig) {
	r.v.SetFrame(0, 0, 100, 100)
	r.paint(image.Pt(200, 200), 2)
	stop := make(chan struct{})
	loopDone := make(chan struct{})
	var worst, painted atomic.Int64
	go func() { // the view's loop
		defer close(loopDone)
		for {
			select {
			case <-stop:
				return
			default:
			}
			t0 := time.Now()
			r.paint(image.Pt(200, 200), 2)
			n := painted.Add(1)
			if d := int64(time.Since(t0)); d > worst.Load() {
				worst.Store(d)
			}
			if n%10 == 0 {
				col := red
				if n%20 == 0 {
					col = green
				}
				r.c.setColor(col)
			}
			time.Sleep(2 * time.Millisecond)
		}
	}()
	var wg sync.WaitGroup
	var pictures, unsettled atomic.Int64
	errs := make(chan error, 2)
	for range 2 { // two capturers
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 15 {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				img, err := r.v.Snapshot(ctx, nil)
				cancel()
				if errors.Is(err, ErrSnapshotUnsettled) {
					unsettled.Add(1)
					continue // said, not an old picture
				}
				if err != nil {
					errs <- err
					return
				}
				pictures.Add(1)
				if p := img.RGBAAt(100, 100); p != rgbaOf(red) && p != rgbaOf(green) {
					errs <- errors.New("a picture of no whole state")
					return
				}
			}
		}()
	}
	p0 := painted.Load()
	wg.Wait()
	p1 := painted.Load()
	close(stop)
	<-loopDone
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if r.c.overlap.Load() {
		t.Error("two calls into the client at once")
	}
	if pictures.Load() == 0 {
		t.Error("no capture succeeded beside the view's frames")
	}
	if p1-p0 < 10 {
		t.Errorf("the view drew %d frames while 30 captures ran: starved", p1-p0)
	}
	t.Logf("pictures %d, unsettled %d; view frames during the captures %d; slowest view frame %v (a capture's frame and rasterising wait included)",
		pictures.Load(), unsettled.Load(), p1-p0, time.Duration(worst.Load()))
}
