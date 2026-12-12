package giosurface

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
)

// Snapshot's errors. Each says why no picture was made; none is ever an
// old picture.
var (
	// ErrSnapshotClosed: the view is closed or has ended.
	ErrSnapshotClosed = errors.New("giosurface: snapshot: the view is closed")
	// ErrSnapshotNoView: the native view is not made yet (or never will be).
	ErrSnapshotNoView = errors.New("giosurface: snapshot: the view is not made yet")
	// ErrSnapshotNoSize: the view has no size (no frame set, or an empty
	// one) or no known scale, and has never drawn.
	ErrSnapshotNoSize = errors.New("giosurface: snapshot: the view has no size or scale yet")
	// ErrSnapshotTooBig: the picture would be larger than SnapshotMaxSide
	// on a side.
	ErrSnapshotTooBig = errors.New("giosurface: snapshot: the view is too large to capture")
	// ErrSnapshotUnsettled: the client was still changing (asking for
	// frames, or settled said no) when ctx ended.
	ErrSnapshotUnsettled = errors.New("giosurface: snapshot: the editor did not settle in time")
	// ErrSnapshotMainThread: called on the main thread with the view on
	// screen: the frame it would wait for needs that thread.
	ErrSnapshotMainThread = errors.New("giosurface: snapshot: the view is on screen and the caller holds the main thread its frame needs")
	// ErrSnapshotNoFrame: the view, on screen, drew no frame after it was
	// asked for one before ctx ended (Snapshot never draws ahead of it).
	ErrSnapshotNoFrame = errors.New("giosurface: snapshot: the view on screen drew no frame in time")
)

// SnapshotMaxSide is the longest side, in device pixels, Snapshot draws.
const SnapshotMaxSide = 8192

// Snapshot pictures the client's current state: device pixels at the
// view's size and scale, rasterised offscreen by Gio's GPU renderer, on
// the opaque white Gio's window clears to (where the client paints
// nothing). It never returns an older picture than the state; where it
// cannot make a fresh one it returns an error. Which frame it pictures
// depends on whether the view draws frames now (onScreen):
//
//   - On screen (the view not hidden, with a frame, in a window AppKit may
//     display: visible, not minimised, not fully covered, the application
//     not hidden): Snapshot asks the view for a frame and pictures the paint
//     of the view's next real frame, the one the screen shows. It never runs
//     a frame of its own there: a frame drawn ahead of the screen would run
//     the work queued for the next frame and lay out a state the screen
//     never showed, and the next real frame handles its input before it
//     paints, so a press would act on that state (ui: an action is aimed at
//     what the screen shows).
//   - Off screen (hidden by SetHidden, no frame or an empty one, the window
//     ordered out, minimised or covered, the application hidden): no frame
//     will come (AppKit displays no window off the screen), so Snapshot lays
//     out a frame of its own (client.Frame, the renderer the view uses) and
//     pictures that. Nobody sees the view, so nobody can aim at it; the
//     view's next real frame paints anew.
//
// Either way, settled, if not nil, is asked under the lock every event the
// view handles holds (it may read the client's state): the picture is of a
// frame after which settled says true and no one asked for another frame
// (a wake, an Invalidate). Otherwise Snapshot asks for a frame and looks
// again, until ctx ends (ErrSnapshotUnsettled). Whether the view is on
// screen is asked again at each try (the main thread answers; every 100 ms
// while it waits for a real frame), so a view that goes off screen while
// Snapshot waits is pictured by a frame of its own, and one that comes on
// screen is pictured from its next real frame. The lock is held for one
// frame, or for rasterising a paint: the view's own frames wait for that,
// never more.
//
// On the main thread with the view on screen it cannot wait for a frame
// (the frame needs that thread): ErrSnapshotMainThread at once. Off screen
// it draws its own frame there as anywhere.
//
// The size is the view's frame as last set, in device pixels at the scale
// it last drew with (before any frame: SetScale's, else the parent
// window's when the view joined it); a real frame's paint is pictured at
// the size it was painted. Any goroutine, the host's UI thread included:
// on the main thread it asks the platform directly and never waits for it
// or for a frame. The platform is asked at most every screenRecheck; the
// host's own word (SetHidden, the frame) is read at every try.
func (v *View) Snapshot(ctx context.Context, settled func() bool) (img *image.RGBA, err error) {
	defer safego.Catch("giosurface: View.Snapshot", func(what string, r any, stack []byte) {
		v.panicked(what, r, stack)
		img, err = nil, panicErr(what, r, stack)
	})
	sn := &snapper{v: v, ctx: ctx, settled: settled, tick: time.NewTicker(5 * time.Millisecond), painted: -1}
	defer sn.release()
	for {
		if v.isClosed() {
			return nil, ErrSnapshotClosed
		}
		s := v.surf.Load()
		if s == nil {
			select {
			case <-v.done:
				return nil, ErrSnapshotClosed
			default:
			}
			if err := sn.wait(); err == ErrSnapshotClosed {
				return nil, err
			} else if err != nil {
				return nil, ErrSnapshotNoView
			}
			continue
		}
		on, err := sn.onScreen()
		if err != nil {
			return nil, err
		}
		if on {
			img, off, err := sn.shown(s)
			if err != nil || !off {
				return img, err
			}
			continue // gone off screen: a frame of its own
		}
		if !s.clientMu.TryLock() {
			if err := sn.wait(); err != nil {
				return nil, err
			}
			continue
		}
		img, again, err := sn.frame(s)
		if err != nil || !again {
			return img, err
		}
		if err := sn.wait(); err != nil {
			return nil, err
		}
	}
}

// snapper is one Snapshot's state.
type snapper struct {
	v       *View
	ctx     context.Context
	settled func() bool
	tick    *time.Ticker
	win     *headless.Window
	// the platform's last answer to onScreen, and when it was asked
	askedAt time.Time
	lastOn  bool
	// painted is the view's real paints (surface.painted) at the last try
	// of a frame of its own; -1 before one. Own frames do not move it.
	painted int
	// drew: it moved, so the view draws: the next decision is on screen,
	// and the platform is asked afresh after that.
	drew bool
}

func (sn *snapper) release() {
	sn.tick.Stop()
	if sn.win != nil {
		sn.win.Release()
	}
}

// wait is one tick, or why not.
func (sn *snapper) wait() error {
	select {
	case <-sn.ctx.Done():
		return ErrSnapshotUnsettled
	case <-sn.v.closing:
		return ErrSnapshotClosed
	case <-sn.v.done:
		return ErrSnapshotClosed
	case <-sn.tick.C:
		return nil
	}
}

// onScreen: does the view draw frames now? Off screen for certain when the
// host hid it or gave it no area; otherwise the platform says (on the main
// thread: there at once, else posted and waited for, bounded by ctx and
// Close). A platform that cannot tell is taken as on screen: Snapshot then
// waits for a real frame, and if none comes returns an error, never a
// frame ahead of the screen.
func (sn *snapper) onScreen() (bool, error) {
	v := sn.v
	v.mu.Lock()
	off := v.hidden || !v.hasFrame || v.frame.w <= 0 || v.frame.h <= 0
	v.mu.Unlock()
	if off {
		return false, nil
	}
	if sn.drew { // a real frame came since the last own try (frame)
		sn.drew = false
		return true, nil
	}
	n, ok := v.native.(screenNative)
	if !ok && v.screenTest == nil {
		return true, nil
	}
	if !sn.askedAt.IsZero() && time.Since(sn.askedAt) < screenRecheck {
		return sn.lastOn, nil
	}
	if v.screenTest != nil { // tests: the platform's answer, asked here
		sn.askedAt, sn.lastOn = time.Now(), v.screenTest()
		return sn.lastOn, nil
	}
	if v.onMain() {
		sn.askedAt, sn.lastOn = time.Now(), n.onScreen()
		return sn.lastOn, nil
	}
	ch := make(chan bool, 1)
	v.post(func() { ch <- n.onScreen() })
	select {
	case on := <-ch:
		sn.askedAt, sn.lastOn = time.Now(), on
		return on, nil
	case <-sn.ctx.Done():
		return false, fmt.Errorf("%w: the main thread did not answer whether the view is on screen", ErrSnapshotUnsettled)
	case <-v.closing:
		return false, ErrSnapshotClosed
	case <-v.done:
		return false, ErrSnapshotClosed
	}
}

// screenRecheck is how often Snapshot asks the platform again whether the
// view is on screen (each ask is a trip to the main thread).
const screenRecheck = 100 * time.Millisecond

// shown pictures the view's next real frame: it asks for one, waits for a
// paint made after the ask, and rasterises it if settled (as Snapshot
// says); if not, it asks again. off: the view went off screen meanwhile
// (no frame will come; the caller draws one).
func (sn *snapper) shown(s *surface) (img *image.RGBA, off bool, err error) {
	if sn.v.onMain() {
		// The real frame needs this thread (AppKit displays on it; Gio's
		// Frame waits for it): no waiting here, and no older paint.
		return nil, false, ErrSnapshotMainThread
	}
	var p0 int
	asked, sawPaint := false, false
	next := time.Now().Add(screenRecheck)
	for {
		if s.clientMu.TryLock() {
			if s.ended || sn.v.isClosed() {
				s.clientMu.Unlock()
				return nil, false, ErrSnapshotClosed
			}
			switch {
			case !asked:
				p0 = s.painted
			case s.painted == p0:
				// no paint yet
			case s.asked.Load() || sn.settled != nil && !sn.settled():
				p0, asked, sawPaint = s.painted, false, true // another frame is due; ask for it
			default:
				img, err := sn.raster(s, s.paintSize, &s.paintCall) // unlocks
				return img, false, err
			}
			s.clientMu.Unlock()
			if !asked {
				asked = true
				s.wakeUp()
			}
		}
		if err := sn.wait(); err != nil {
			if err == ErrSnapshotUnsettled && !sawPaint {
				err = ErrSnapshotNoFrame
			}
			return nil, false, err
		}
		if time.Now().After(next) {
			on, err := sn.onScreen()
			if err != nil {
				return nil, false, err
			}
			if !on {
				return nil, true, nil
			}
			next = time.Now().Add(screenRecheck)
		}
	}
}

// raster rasterises call at size onto opaque white, with s.clientMu held:
// the ops call into the shaper's glyph cache, which the view's next frame
// may change, so they are rasterised before the lock goes; it lets go of
// the lock before the read-back.
func (sn *snapper) raster(s *surface, size image.Point, call *op.CallOp) (*image.RGBA, error) {
	locked := true
	defer func() {
		if locked {
			s.clientMu.Unlock()
		}
	}()
	var ops op.Ops
	area := clip.Rect(image.Rectangle{Max: size}).Push(&ops)
	paint.Fill(&ops, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}) // Gio's window clear
	call.Add(&ops)
	area.Pop()
	if sn.win == nil || sn.win.Size() != size {
		if sn.win != nil {
			sn.win.Release()
			sn.win = nil
		}
		w, err := headless.NewWindow(size.X, size.Y)
		if err != nil {
			return nil, fmt.Errorf("giosurface: snapshot: offscreen GPU target: %w", err)
		}
		sn.win = w
	}
	if err := sn.win.Frame(&ops); err != nil {
		return nil, fmt.Errorf("giosurface: snapshot: offscreen frame: %w", err)
	}
	locked = false
	s.clientMu.Unlock()
	img := image.NewRGBA(image.Rectangle{Max: size})
	if err := sn.win.Screenshot(img); err != nil {
		return nil, fmt.Errorf("giosurface: snapshot: read-back: %w", err)
	}
	return img, nil
}

// frame is one try at a frame of Snapshot's own (the view off screen),
// with s.clientMu held: it lets go of it before it returns. again: the
// client was not settled, try later.
func (sn *snapper) frame(s *surface) (img *image.RGBA, again bool, err error) {
	locked := true
	defer func() {
		if locked {
			s.clientMu.Unlock()
		}
	}()
	v := sn.v
	if s.ended || v.isClosed() {
		return nil, false, ErrSnapshotClosed
	}
	// The view drew a real frame since the last try: it is drawing, so on
	// screen, whatever the platform said less than screenRecheck ago. No
	// frame of its own: the next try waits for a real one (shown).
	moved := sn.painted >= 0 && s.painted != sn.painted
	sn.painted = s.painted
	if moved {
		sn.drew, sn.askedAt = true, time.Time{}
		return nil, true, nil
	}
	size, scale, err := v.snapSize(s)
	if err != nil {
		return nil, false, err
	}
	woke := s.woke.Load()
	var ops op.Ops
	m := op.Record(&ops)
	s.setScale(scale) // the view's next frame sets its own
	s.begin(&ops)
	info := port.FrameInfo{
		Now:        time.Now(),
		Size:       port.Point{X: float32(size.X) / scale, Y: float32(size.Y) / scale},
		Scale:      scale,
		PrevSubmit: s.prevSubmit,
	}
	s.client.Frame(snapHost{s}, info, s, s)
	s.end()
	call := m.Stop()
	// The view's next frame paints anew: what it painted last is older than
	// this frame's state, and a replay would show it (paint).
	defer s.wakeUp()
	if sn.settled != nil && !sn.settled() || s.woke.Load() != woke {
		return nil, true, nil
	}
	locked = false
	img, err = sn.raster(s, size, &call) // unlocks
	return img, false, err
}

// snapSize is the picture's size in device pixels and its scale: the
// view's frame now, at the scale it last drew with. s.clientMu held.
func (v *View) snapSize(s *surface) (image.Point, float32, error) {
	scale := s.paintScale
	if s.painted == 0 || scale <= 0 {
		scale = v.hostScale()
		if scale <= 0 {
			scale = math.Float32frombits(v.nativeScale.Load())
		}
	}
	v.mu.Lock()
	fr, has := v.frame, v.hasFrame
	v.mu.Unlock()
	var size image.Point
	switch {
	case has && fr.w > 0 && fr.h > 0 && scale > 0:
		size = image.Pt(framePx(fr.w, scale), framePx(fr.h, scale))
	case s.painted > 0:
		size = s.paintSize
	}
	if scale <= 0 || size.X <= 0 || size.Y <= 0 {
		return image.Point{}, 0, ErrSnapshotNoSize
	}
	if size.X > SnapshotMaxSide || size.Y > SnapshotMaxSide {
		return image.Point{}, 0, fmt.Errorf("%w: %dx%d px, at most %d a side", ErrSnapshotTooBig, size.X, size.Y, SnapshotMaxSide)
	}
	return size, scale, nil
}

// snapHost is the view's port.Host for a Snapshot frame: what needs a
// frame's context (a clipboard write, a paste, a focus ask) is made at the
// view's next frame; a wake goes through the waker, never inline (the
// caller may be the main thread).
type snapHost struct{ *surface }

func (h snapHost) Invalidate()              { h.wakeUp() }
func (h snapHost) WriteClipboard(t string)  { h.owe(func() { h.surface.WriteClipboard(t) }) }
func (h snapHost) RequestPaste()            { h.owe(h.surface.RequestPaste) }
func (h snapHost) RequestFocus()            { h.owe(h.surface.RequestFocus) }
func (h snapHost) InvalidateAt(t time.Time) { h.surface.InvalidateAt(t) }
func (h snapHost) SetCursor(c port.Cursor)  { h.surface.SetCursor(c) }
func (h snapHost) owe(f func())             { h.owed = append(h.owed, f); h.wakeUp() }

// OffscreenFrame says this frame is a picture's, run on the goroutine of
// Snapshot's caller, not the view's (port.OffscreenFramer: embed's client
// and ui's workspace go by it).
func (snapHost) OffscreenFrame() bool { return true }

var _ port.OffscreenFramer = snapHost{}
