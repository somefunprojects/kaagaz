package giosurface

import (
	"fmt"
	"image"
	"sync/atomic"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/op"

	"github.com/somefunprojects/kaagaz/port"
)

// OffscreenOptions sizes an offscreen surface. Width and Height are logical
// px; the image is Width*Scale by Height*Scale device px.
type OffscreenOptions struct {
	Width, Height float32
	Scale         float32 // device px per logical px; 0 means 2
	SystemFonts   bool
}

// FrameTimes is the CPU time of one frame, split at the port boundary.
type FrameTimes struct {
	// Events is the time spent in the client handling the input delivered
	// since the previous frame (Event and TextInput calls).
	Events time.Duration
	// Build is the whole client.Frame call: layout plus recording the paint
	// list, including the backend calls it makes.
	Build time.Duration
	// Backend is the part of Events+Build spent inside the backend's Shaper
	// and Canvas (shaping, op recording). Events+Build-Backend is the view.
	Backend time.Duration
}

// View is the time spent in view code alone.
func (t FrameTimes) View() time.Duration { return t.Events + t.Build - t.Backend }

// Offscreen drives a port.Client without a window: input is fed by the
// caller, frames are recorded by the same renderer the window uses, and
// Render rasterises them with Gio's GPU renderer into an image (Metal
// offscreen on macOS). It needs a GPU but no display, so it works with the
// screen locked or asleep.
type Offscreen struct {
	client port.Client
	r      *renderer
	tr     timedRenderer
	win    *headless.Window
	ops    op.Ops
	size   port.Point // logical

	pending   []port.Event // answers to host requests, delivered before the next frame
	clipboard string
	dirty     bool
	wake      time.Time
	cursor    port.Cursor
	events    time.Duration
	prevGPU   time.Duration
	recorded  bool
	woken     atomic.Bool // the client asked for a frame from another goroutine
}

// NewOffscreen creates the surface and its GPU target. The client is
// focused, as a freshly opened window is after its first frame.
func NewOffscreen(client port.Client, opt OffscreenOptions) (*Offscreen, error) {
	if opt.Scale == 0 {
		opt.Scale = 2
	}
	o := &Offscreen{client: client, r: newRenderer(opt.SystemFonts), dirty: true}
	o.r.setScale(opt.Scale)
	o.tr.r = o.r
	if err := o.Resize(opt.Width, opt.Height); err != nil {
		return nil, err
	}
	if wk, ok := client.(port.Wakeable); ok {
		wk.SetWake(func() { o.woken.Store(true) })
	}
	o.Send(port.FocusEvent{Focused: true})
	return o, nil
}

// Resize changes the logical size, as a window resize would.
func (o *Offscreen) Resize(w, h float32) error {
	px := image.Pt(int(w*o.r.scale+0.5), int(h*o.r.scale+0.5))
	if px.X <= 0 || px.Y <= 0 {
		return fmt.Errorf("giosurface: bad offscreen size %vx%v", w, h)
	}
	win, err := headless.NewWindow(px.X, px.Y)
	if err != nil {
		return fmt.Errorf("giosurface: offscreen GPU target: %w", err)
	}
	if o.win != nil {
		o.win.Release()
	}
	o.win, o.dirty = win, true
	o.size = port.Point{X: float32(px.X) / o.r.scale, Y: float32(px.Y) / o.r.scale}
	return nil
}

// Release frees the GPU target.
func (o *Offscreen) Release() {
	if o.win != nil {
		o.win.Release()
		o.win = nil
	}
}

// Send delivers input events to the client, in order, before the next frame.
func (o *Offscreen) Send(evs ...port.Event) {
	t := time.Now()
	for _, e := range evs {
		o.client.Event(o, e)
	}
	o.events += time.Since(t)
}

// Type inserts text the way the window does for committed keyboard text: it
// replaces the client's current selection through the TextInputClient.
func (o *Offscreen) Type(text string) {
	t := time.Now()
	ti := o.client.TextInput()
	a, b := ti.Selection()
	ti.ReplaceText(min(a, b), max(a, b), text)
	o.dirty = true
	o.events += time.Since(t)
}

// Frame builds one frame at time now and returns its CPU cost. It does not
// touch the GPU; call Render for pixels.
func (o *Offscreen) Frame(now time.Time) FrameTimes {
	if len(o.pending) > 0 {
		p := o.pending
		o.pending = nil
		o.Send(p...)
	}
	o.dirty, o.wake = false, time.Time{}
	o.woken.Store(false)
	o.ops.Reset()
	o.r.begin(&o.ops)
	info := port.FrameInfo{Now: now, Size: o.size, Scale: o.r.scale, PrevSubmit: o.prevGPU}
	t := time.Now()
	o.client.Frame(o, info, &o.tr, &o.tr)
	build := time.Since(t)
	o.r.end()
	ft := FrameTimes{Events: o.events, Build: build, Backend: o.tr.spent}
	o.events, o.tr.spent, o.recorded = 0, 0, true
	return ft
}

// Render rasterises the last built frame and returns it with the CPU time
// of the GPU submit (Gio's op decoding, path and atlas upkeep, command
// encoding), which is what the window pays in e.Frame. The read-back that
// follows is not included.
func (o *Offscreen) Render() (*image.RGBA, time.Duration, error) {
	if !o.recorded {
		o.Frame(time.Now())
	}
	t := time.Now()
	if err := o.win.Frame(&o.ops); err != nil {
		return nil, 0, fmt.Errorf("giosurface: offscreen frame: %w", err)
	}
	o.prevGPU = time.Since(t)
	img := image.NewRGBA(image.Rectangle{Max: o.win.Size()})
	if err := o.win.Screenshot(img); err != nil {
		return nil, 0, fmt.Errorf("giosurface: offscreen read-back: %w", err)
	}
	return img, o.prevGPU, nil
}

// Dirty reports whether the client asked for another frame since the last.
func (o *Offscreen) Dirty() bool { return o.dirty || o.woken.Load() }

// WakeAt is the earliest timed redraw the client asked for (zero: none).
func (o *Offscreen) WakeAt() time.Time { return o.wake }

// Clipboard returns what the client last wrote; SetClipboard is what a
// paste request will be answered with.
func (o *Offscreen) Clipboard() string     { return o.clipboard }
func (o *Offscreen) SetClipboard(s string) { o.clipboard = s }

// Cursor is the pointer cursor the client last asked for.
func (o *Offscreen) Cursor() port.Cursor { return o.cursor }

// ---------------------------------------------------------------- port.Host

func (o *Offscreen) Invalidate() { o.dirty = true }

func (o *Offscreen) InvalidateAt(t time.Time) {
	if o.wake.IsZero() || t.Before(o.wake) {
		o.wake = t
	}
}

func (o *Offscreen) WriteClipboard(t string) { o.clipboard = t }

func (o *Offscreen) RequestPaste() {
	o.pending = append(o.pending, port.PasteEvent{Text: o.clipboard})
	o.dirty = true
}

func (o *Offscreen) SetCursor(c port.Cursor) { o.cursor = c }

func (o *Offscreen) RequestFocus() {}

// ---------------------------------------------------------------- timing

// timedRenderer forwards to the renderer and adds up the time spent there,
// so a frame's cost can be split into view and backend. Two clock reads per
// call cost about 40 ns on this machine, a few microseconds per frame.
type timedRenderer struct {
	r     *renderer
	spent time.Duration
}

func (t *timedRenderer) ShapeLine(text string, runs []port.FontRun) *port.ShapedLine {
	t0 := time.Now()
	l := t.r.ShapeLine(text, runs)
	t.spent += time.Since(t0)
	return l
}

func (t *timedRenderer) FontMetrics(f port.FontSpec) port.Metrics {
	t0 := time.Now()
	m := t.r.FontMetrics(f)
	t.spent += time.Since(t0)
	return m
}

// LoadFont implements port.FontLoader.
func (t *timedRenderer) LoadFont(f port.FontFile) error {
	t0 := time.Now()
	err := t.r.LoadFont(f)
	t.spent += time.Since(t0)
	return err
}

// FaceAt implements port.FaceReporter.
func (t *timedRenderer) FaceAt(l *port.ShapedLine, off int) port.Face { return t.r.FaceAt(l, off) }

func (t *timedRenderer) Fill(r port.Rect, c port.Color) {
	t0 := time.Now()
	t.r.Fill(r, c)
	t.spent += time.Since(t0)
}

func (t *timedRenderer) FillPath(poly []port.Point, c port.Color) {
	t0 := time.Now()
	t.r.FillPath(poly, c)
	t.spent += time.Since(t0)
}

func (t *timedRenderer) Glyphs(l *port.ShapedLine, from, to int, origin port.Point, c port.Color) {
	t0 := time.Now()
	t.r.Glyphs(l, from, to, origin, c)
	t.spent += time.Since(t0)
}

func (t *timedRenderer) PushClip(r port.Rect) {
	t0 := time.Now()
	t.r.PushClip(r)
	t.spent += time.Since(t0)
}

func (t *timedRenderer) PushTransform(a port.Affine) { t.r.PushTransform(a) }
func (t *timedRenderer) Pop()                        { t.r.Pop() }
