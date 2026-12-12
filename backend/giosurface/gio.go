// Package giosurface implements the surface port on Gio's LOW layers only:
// app.Window, op/clip/paint, text.Shaper, io/key + io/pointer events.
// No gioui.org/widget, no material theme. This package is the only one in
// the module that imports gioui.org (a test enforces it): gio.go is the windowed path,
// offscreen.go renders to an image, render.go is the shaping and canvas code
// they share.
//
// The windowed path has two hosts. Main and Run open a window of their own.
// NewView (view.go, view_darwin.go, view_darwin.m) puts the same surface, as
// a native view, inside a window the host application owns; README.md says
// how a host uses it and which threads may do what.
package giosurface

import (
	"errors"
	"fmt"
	"image"
	"io"
	"maps"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/resizetrace"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
)

type Options struct {
	Title         string
	Width, Height float32 // dp
	SystemFonts   bool    // also load system fonts: fallback for CJK, emoji, symbols; enables e.g. "Menlo"
	// OnClose, if set, is called by Main exactly once on every clean exit,
	// before the process ends: when the window has closed (or failed after
	// opening), when the application terminates without closing it (macOS:
	// cmd-Q, the Dock's Quit, a logout), and after Quit. The client's close
	// path (save state, stop workers) runs there. It never races a frame or
	// an event: after a close it runs on the goroutine that ran the window;
	// at a termination, while the main thread waits for it, once the event
	// in hand is done and with no further one handled (quit.go).
	OnClose func()
	// MayClose, if set, is asked before the program closes at the person's
	// gesture, the window's close button and (macOS) cmd-Q and the Dock's
	// Quit, and before that close has begun: false keeps the window open
	// and the program running (the client says why; the window is asked
	// for a frame). Not asked at a logout, a restart or a shutdown, nor
	// for Quit (a signal), nor for a close of the program's own. It runs
	// as the client's events do: never beside a frame or an event (on the
	// window's goroutine, or on the main thread under eventMu, after the
	// input from before the quit has reached the client: mayTerminate).
	MayClose func() bool
}

// Main runs the window on a goroutine and the platform loop on the calling
// (main) goroutine, as macOS requires. When the window closes it calls
// opt.OnClose, then exits the process (the platform loop does not return);
// it returns only if the window could not be opened. The other clean exits
// call opt.OnClose too: see Options.OnClose and Quit.
func Main(client port.Client, opt Options) (err error) {
	// Gio v0.10.3 panics instead of reporting the error when the display
	// link cannot be created (display asleep, screen locked, no display):
	// the half-built view is released before its handle is set, and its
	// dealloc calls back into Go with handle 0. That panic unwinds through
	// the Cocoa frames to here, on the main goroutine. Nothing has been
	// drawn and the process is about to exit, so abandoning those frames is
	// safe; turning it into an error lets callers print something useful.
	defer func() {
		if r := recover(); r != nil {
			if windowUp.Load() { // a real bug after the window opened: do not hide it
				panic(r)
			}
			mainCloser.Store(nil) // no window of Main's: a termination or Quit leaves the caller alone
			err = fmt.Errorf("giosurface: cannot open a window (is the display asleep or the screen locked?): %v", r)
		}
	}()
	closing := newCloser(opt.OnClose)
	closing.ask = opt.MayClose
	mainCloser.Store(closing)
	observeTerminate()
	safego.Go("giosurface: Main's window", exitOnPanic, func() {
		err := runWindow(client, opt, &mainWindow)
		closing.run()
		if err != nil {
			display.Fatalf("%v", err)
		}
		os.Exit(0)
	})
	app.Main()
	return nil
}

// windowUp is set once a frame has been drawn: from then on a panic on the
// main goroutine is not a failure to open the window.
var windowUp atomic.Bool

// Run opens a window and drives client until the window closes.
func Run(client port.Client, opt Options) error { return runWindow(client, opt, nil) }

// runWindow is Run; the window is stored in *made (Main's, for Quit).
func runWindow(client port.Client, opt Options, made *atomic.Pointer[app.Window]) error {
	w := new(app.Window)
	if made != nil {
		made.Store(w)
	}
	w.Option(app.Title(opt.Title), app.Size(unit.Dp(opt.Width), unit.Dp(opt.Height)))
	s := &surface{w: w, client: client, renderer: newRenderer(opt.SystemFonts), ofMain: made != nil}
	// One Gio window is created at a time, so that an embedded view being
	// created can tell its own new window from any other (view_darwin.m).
	s.gate = acquireWindowGate()
	defer s.gate.release()
	hookKeys()
	return s.run()
}

// run drives the client until Gio destroys the window: the standalone
// window (Run) and an embedded view (NewView) are two hosts of this code.
// After the first Event call nothing here should call Window.Option or
// Window.Perform: an embedded view has no window of its own, and Gio's
// driver is given a stand-in that ignores them (view_darwin.m).
func (s *surface) run() error {
	if name := os.Getenv("DT_IME_TRACE"); name != "" {
		f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return fmt.Errorf("giosurface: DT_IME_TRACE: %w", err)
		}
		defer f.Close()
		s.trace = &imeTrace{w: f}
	}
	// Every surface has the goroutine that wakes Gio, Wakeable client or
	// not: the surface wakes itself too (gaining the keyboard, handle).
	defer s.startWaker(s.invalidate)()
	if wk, ok := s.client.(port.Wakeable); ok {
		wk.SetWake(s.wakeUp) // safe from any goroutine, the main thread included
	}
	defer func() {
		s.clientMu.Lock()
		s.ended = true // no Snapshot frame after the loop (the client is being closed)
		s.clientMu.Unlock()
	}()
	return s.loop()
}

// surface is the windowed path: app.Window events in, renderer ops out.
type surface struct {
	report func(what string, r any, stack []byte) // the view's report of a panic (View.panicked); nil: safego.Unowned
	*renderer
	w *app.Window
	// inval: the gate every Invalidate of w from our goroutines goes through
	// (wakegate.go); nil: called directly (a standalone window).
	inval    *wakeGate
	client   port.Client
	frameOps op.Ops
	gtx      layout.Context

	inFrame, dispatching, focusedOnce bool
	up                                key.Name // a key-up drained, told before the next event (drain)
	taking, short                     bool     // the last take (takeInput), and it had to stop
	ofMain                            bool     // the window Main opened (see handle)
	// macOS: keys the client got a Stroke for, until their key-up (drain) or the keyboard changing hands (tellFocus).
	stroked map[key.Name]bool

	// Embedded view (NewView); see the focus rule below and tellFocus. An
	// embedded view starts with platBlurred set: the host has the keyboard
	// until the platform says the view does.
	hostKey func() bool // embedded view: is the host's window key? (nil: standalone, Gio tracks it)
	onFocus func()      // embedded view: the platform's or the client's focus changed
	// Embedded view on Linux (view_linux.go): the host's scale (0: Gio's),
	// a press in the view (X never moves the keyboard on a click), whether
	// the editor has marked text, and the platform view Gio made (an error
	// ends the view: it cannot be embedded).
	hostScale func() float32
	onPress   func()
	onMarked  func(bool)
	onView    func(app.ViewEvent) error // errViewEnded: the loop ends now
	abortErr  error

	gate       *gateHold // held by the caller of run until this surface's window exists
	cursor     port.Cursor
	mods       key.Modifiers // current physical modifiers (flagsChanged / key / pointer)
	prevSubmit time.Duration

	lastSel     key.SelectionCmd
	lastSnippet key.Snippet
	trace       *imeTrace // non-nil: every input-method call is written down (imetrace.go)

	clicks     clickCounter
	buttonDown bool // a press was delivered and neither its release nor a cancel yet
	// Where and when the pointer was last seen during that press: what a
	// cancelled press is released with (endPress).
	pressPos  port.Point
	pressMods port.Mods
	pressTime time.Duration

	// Keyboard focus as the client is told it: Gio's key focus on our tag
	// (keyFocus) AND the platform's word that this view has the keyboard
	// (app.ConfigEvent's Focused: first responder of the key window). The
	// first frame asks Gio for key focus, which Gio grants whatever the
	// first responder is: with two views in one host window, both believed
	// they had the keyboard (notes/design/11-*.md, "Spike 2026-11-20").
	// platBlurred is false until the platform says otherwise, so a surface
	// that never hears from it (a test rig) keeps Gio's word alone.
	keyFocus, platBlurred, toldFocus bool
	gotInput                         bool // the frame being built delivered input
	// Hover (R47.7): a frame nobody asked for whose input, if any, was
	// pointer moves with no button down replays the last paint instead of
	// painting (see paint). asked is set by every request for a
	// frame (Invalidate, the client's wake), askAt is the earliest timed
	// one; nonHover says the frame being built delivered other input.
	asked      atomic.Bool
	wake       chan struct{} // wakeUp to the goroutine that invalidates (run)
	askAt      time.Time
	nonHover   bool
	paintOps   op.Ops
	paintCall  op.CallOp
	paintSize  image.Point
	paintScale float32
	painted    int       // client frames painted (tests)
	warmUntil  time.Time // keep frames coming until then (see frame)

	// clientMu is held for every event the loop handles (handleLocked)
	// and for each frame View.Snapshot lays out: the client, and the
	// surface state its calls touch, have one user at a time. ended: the
	// loop has returned, no frame may follow (clientMu). owed: host calls
	// a Snapshot frame made that need a frame's context (a clipboard
	// write, a paste, a focus ask), made at the next frame (clientMu).
	clientMu sync.Mutex
	ended    bool
	owed     []func()
	// woke counts the frames asked for (wakeUp, Invalidate outside a
	// frame): a Snapshot whose frame saw it move has not seen the end.
	woke atomic.Uint64
}

// warmFor is how long frames keep coming after the last input. Gio runs the
// display link only while a frame is pending: after each frame it stops the
// link, and the next input event starts it again and waits for its first
// callback before anything is drawn. In a burst of input (a drag selection,
// held arrow keys, typing) that start-up would be paid on every event.
// Asking for the next frame while input is recent keeps the link running,
// so an event is drawn at the very next refresh. Once input stops, frames
// stop too: an idle window still wakes for nothing but the caret blink.
const warmFor = 150 * time.Millisecond

// clickCounter turns presses into click counts: presses within 400 ms and
// 4 logical px of the previous one continue its run.
type clickCounter struct {
	n   int
	at  time.Duration
	pos port.Point
}

func (c *clickCounter) press(t time.Duration, p port.Point) int {
	dx, dy := p.X-c.pos.X, p.Y-c.pos.Y
	if c.n > 0 && t-c.at <= 400*time.Millisecond && t >= c.at && dx*dx+dy*dy <= 16 {
		c.n++
	} else {
		c.n = 1
	}
	c.at, c.pos = t, p
	return c.n
}

// errViewEnded, from onView: Gio has let go of its window for good. Gio
// v0.10.3's X11 driver reports the invalid view event, then DestroyEvent,
// after it has destroyed the window and closed its display; but the
// DestroyEvent leaves the Window without a driver, and Window.Event, called
// for it, first makes a new window (mapped at the root, its display and pipe
// never closed). So the loop never asks for that DestroyEvent: gioEnded
// reads it, and its error, where Gio keeps it.
var errViewEnded = errors.New("giosurface: Gio's window is gone")

// gioEnded, set by the platform: given an invalid view event, the
// DestroyEvent Gio has already queued behind it, if Gio has let go of its
// window (view_linux.go, x11Ended). nil, or false: the loop goes on reading
// events, and an embedded view ends at errViewEnded. When it is set and
// Gio's fields are not the ones it reads (gioWindowFields), the loop ends
// with ErrGioInternals.
var gioEnded func(*app.Window, app.ViewEvent) (app.DestroyEvent, bool)

func (s *surface) loop() error {
	for {
		e := s.w.Event()
		switch e := e.(type) {
		case app.DestroyEvent:
			if s.abortErr != nil {
				return s.abortErr
			}
			return e.Err
		case app.ViewEvent:
			if gioEnded != nil && !e.Valid() {
				if err := gioWindowFields(); err != nil {
					// Gio's end cannot be read on this Gio: said, not guessed
					// (gio_internals.go). NewView refuses such a Gio before.
					if s.onView != nil {
						s.onView(e)
					}
					return err
				}
				if d, ok := gioEnded(s.w, e); ok {
					// Gio has destroyed its window: the standalone window and
					// an embedded view end here, with Gio's reason.
					if s.onView != nil {
						s.onView(e)
					}
					if s.abortErr != nil {
						return s.abortErr
					}
					return d.Err
				}
			}
			if s.onView != nil {
				switch err := s.onView(e); {
				case err == errViewEnded:
					// Gio has destroyed its window already; asking for the
					// next event would make it a new one (view_linux.go).
					return s.abortErr
				case err != nil && s.abortErr == nil:
					s.abortErr = err
					s.w.Perform(system.ActionClose)
				}
			}
		}
		// The rest, and the focus report every event may owe (a view event
		// included), under handle's rules.
		s.handleLocked(e)
	}
}

// handleLocked is handle under clientMu: a Snapshot's frame never runs
// beside it.
func (s *surface) handleLocked(e event.Event) {
	s.clientMu.Lock()
	defer s.clientMu.Unlock()
	s.handle(e)
}

// handle is one event. For Main's window it runs under eventMu: a
// terminating application waits for it, and none is handled while it
// holds it (quit.go): such an event is dropped, at once (Gio draws an
// empty frame for a dropped FrameEvent). An embedded view's host closes
// the view itself; nothing is taken there.
func (s *surface) handle(e event.Event) {
	if s.ofMain {
		if !eventMu.TryLock() {
			return
		}
		defer eventMu.Unlock()
		if closeBegun() {
			return
		}
	}
	switch e := e.(type) {
	case *app.ClosingEvent:
		// the window's close button (or the window system's close): asked
		// of the client before the close begins (Options.MayClose)
		if s.ofMain {
			ok := mayCloseWindow()
			s.trace.note("closing: may close %v", ok)
			if !ok {
				e.Abort()
			}
		}
	case app.ConfigEvent:
		if s.setPlatformFocus(e.Config.Focused) {
			s.wakeUp() // gaining it: the client hears at the next frame
		}
	case app.FrameEvent:
		// A standalone window is on screen by its first frame; an
		// embedded view let go of the gate when it was taken.
		s.gate.release()
		s.frame(e)
	}
	if s.ofMain && askLater.Swap(false) {
		mayCloseWindow() // a quit cancelled while this event ran: its line (quit.go, mayTerminate)
	}
	// Losing the keyboard is told at once, not at the next frame: a
	// hidden view draws none. (Every Invalidate wakes this loop.)
	if s.toldFocus || s.mods != 0 {
		s.tellFocus()
	}
}

// gioFrames counts the frames Gio drew, every surface of the process,
// whether the client painted or the last paint was replayed. For tests: a
// redraw Gio was asked for shows here even when the client was not asked.
var gioFrames atomic.Uint64

// textInput is the client's input-method side: itself, or, when a trace is
// being written, the recorder in front of it.
func (s *surface) textInput() port.TextInputClient {
	ti := s.client.TextInput()
	if s.trace == nil {
		return ti
	}
	s.trace.ti = ti
	return s.trace
}

func (s *surface) frame(e app.FrameEvent) {
	windowUp.Store(true)
	gioFrames.Add(1)
	gtx := app.NewContext(&s.frameOps, e)
	resizetrace.Mark("gio_frame_begin", float64(e.Size.X), float64(e.Size.Y))
	s.build(gtx, e.Now, e.Size)

	t := time.Now()
	e.Frame(gtx.Ops)
	s.prevSubmit = time.Since(t)
	resizetrace.Mark("gio_frame_end", float64(e.Size.X), float64(e.Size.Y))
}

// build is a frame up to handing its operations to Gio: input to the
// client, then its painting, then the report to the input method. It needs
// a context and no window, so a test can run it on a bare input.Router and
// see the calls a real frame makes (ime_gio_test.go).
func (s *surface) build(gtx layout.Context, now time.Time, size image.Point) {
	s.gtx, s.inFrame = gtx, true
	if s.ofMain {
		mainSurface.Store(s)        // a quit takes the input this context leads to (takeInput)
		display.LogWithoutWaiting() // and may wait for this event, whatever it logs
	}
	defer func() { s.inFrame = false }()
	if s.hostScale != nil {
		if sc := s.hostScale(); sc > 0 {
			gtx.Metric.PxPerDp, gtx.Metric.PxPerSp = sc, sc
		}
	}
	s.setScale(gtx.Metric.PxPerDp)
	if !s.focusedOnce {
		gtx.Execute(key.FocusCmd{Tag: s})
		s.focusedOnce = true
	}
	if len(s.owed) > 0 { // a Snapshot frame's clipboard, paste or focus asks
		owed := s.owed
		s.owed = nil
		for _, f := range owed {
			f()
		}
	}

	// 1. input: events reach the client before it paints, so a keypress is
	// visible in the very frame that delivered it.
	s.trace.note("frame")
	s.dispatching = true
	s.gotInput, s.nonHover = false, false
	s.tellFocus()
	s.drain()
	s.dispatching = false
	if s.gotInput {
		s.warmUntil = now.Add(warmFor)
	}

	// 2. input region for the next frame's events
	area := clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops)
	event.Op(gtx.Ops, s)
	key.InputHintOp{Tag: s, Hint: key.HintText}.Add(gtx.Ops)

	// 3. paint
	s.paint(gtx, now, size)
	s.syncIME()
	// 4. the pointer's shape, after the paint: the client picks it from what
	// this frame painted under the pointer (a scroll, a box that opened), so
	// the frame that shows the change shows the shape with it, not the next.
	// Gio takes the window area's last cursor op; a replayed paint keeps the
	// shape the events of this frame set.
	switch s.cursor {
	case port.CursorText:
		pointer.CursorText.Add(gtx.Ops)
	case port.CursorPointer:
		pointer.CursorPointer.Add(gtx.Ops)
	default:
		pointer.CursorDefault.Add(gtx.Ops)
	}
	area.Pop()
	if s.buttonDown || now.Before(s.warmUntil) {
		gtx.Execute(op.InvalidateCmd{})
	}
}

// paint has the client paint the frame into paintOps and calls it from
// the frame's ops; or, when nobody asked for a frame (no Invalidate, no
// wake, no timed request due, no change of size or scale) and the frame
// delivered no input but hover, calls the last paint again: a still
// pointer, or one moving where the client changes nothing (it saw the move
// and did not ask), costs the client no frame. Frames Gio draws for its own
// reasons (an expose, the warm frames after input) replay too.
func (s *surface) paint(gtx layout.Context, now time.Time, size image.Point) {
	asked := s.asked.Swap(false)
	due := !s.askAt.IsZero() && !now.Before(s.askAt)
	if s.nonHover || asked || due || s.painted == 0 || size != s.paintSize || s.scale != s.paintScale {
		if due {
			s.askAt = time.Time{}
		}
		s.paintOps.Reset()
		m := op.Record(&s.paintOps)
		s.begin(&s.paintOps)
		info := port.FrameInfo{
			Now:        now,
			Size:       port.Point{X: float32(size.X) / s.scale, Y: float32(size.Y) / s.scale},
			Scale:      s.scale,
			PrevSubmit: s.prevSubmit,
		}
		s.client.Frame(s, info, s, s)
		s.end()
		s.paintCall = m.Stop()
		s.paintSize, s.paintScale = size, s.scale
		s.painted++
	}
	s.paintCall.Add(gtx.Ops)
}

// startWaker starts the goroutine wakeUp signals, which calls invalidate
// (the window's Invalidate), and returns what stops it. The wake reaches
// Gio from a goroutine of its own, never from the caller's:
// Window.Invalidate on the macOS main thread deadlocks (Gio 0.10.3: it
// holds invMu while its wakeup runs FlushEvents at once on the main
// thread, whose nextEvent takes invMu again), and the host's UI thread is
// the main thread there. So a client may wake from a host callback (a Fyne
// check's OnChanged calling embed.Editor.SetCapture hung the app on macOS).
func (s *surface) startWaker(invalidate func()) (stop func()) {
	s.wake = make(chan struct{}, 1)
	done := make(chan struct{})
	report := s.report
	if report == nil {
		report = safego.Unowned
	}
	safego.Go("giosurface: the waker", report, func() {
		for {
			select {
			case <-s.wake:
				safego.Run("giosurface: a wake", report, invalidate) // reported; the next wake still goes
			case <-done:
				return
			}
		}
	})
	return func() { close(done) }
}

// reportPanic is s's report of a panic: its view's, or the process's.
func (s *surface) reportPanic(what string, r any, stack []byte) {
	if s.report != nil {
		s.report(what, r, stack)
		return
	}
	safego.Unowned(what, r, stack)
}

// wakeUp is the client's wake: a frame is wanted, from any goroutine. It
// never blocks and never calls into Gio on the caller's thread (run).
func (s *surface) wakeUp() {
	s.woke.Add(1)
	s.asked.Store(true)
	select {
	case s.wake <- struct{}{}:
	default: // a wake is pending already
	}
}

// mapButton is the button Gio names for a press or release; none named is
// the primary's (the client goes by the press's: ui closing.go).
func mapButton(b pointer.Buttons) port.PointerButton {
	switch {
	case b.Contain(pointer.ButtonSecondary):
		return port.ButtonSecondary
	case b.Contain(pointer.ButtonTertiary):
		return port.ButtonTertiary
	}
	return port.ButtonPrimary
}

// pressButton is a press's button: on macOS a ctrl-click with no other
// modifier is the secondary button's, as the platform's own views take it.
func pressButton(goos string, b pointer.Buttons, m port.Mods) port.PointerButton {
	pb := mapButton(b)
	if pb == port.ButtonPrimary && (goos == "darwin" || goos == "ios") && m == port.ModCtrl {
		return port.ButtonSecondary
	}
	return pb
}

func (s *surface) drain() {
	ti := s.textInput()
	mods := key.ModShift | key.ModShortcut | key.ModAlt | key.ModCtrl | key.ModCommand | key.ModSuper
	filters := []event.Filter{
		key.FocusFilter{Target: s},
		transfer.TargetFilter{Target: s, Type: "application/text"},
		pointer.Filter{Target: s, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Scroll | pointer.Cancel | pointer.Move | pointer.Enter | pointer.Leave,
			ScrollX: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
			ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}},
	}
	for _, n := range namedKeys {
		filters = append(filters, key.Filter{Focus: s, Name: n, Optional: mods})
	}
	// Bare modifier presses and releases (flagsChanged: on macOS) update
	// cmd-hover without requiring pointer movement, even before focus settles.
	for _, n := range modKeys {
		filters = append(filters, key.Filter{Name: n, Optional: mods})
	}
	// Every shortcut chord goes to the client: which of them mean something
	// is its keymap's business, not the backend's.
	chordKeys := shortcutKeys
	if runtime.GOOS == "darwin" {
		// macOS: one filter a key, any modifiers. Gio matches a key-up against
		// the filters already given, so a chord's key let go after its
		// modifier must pass before its Stroke is drained (key-ups: below).
		chordKeys = nil
		for _, n := range shortcutKeys {
			filters = append(filters, key.Filter{Focus: s, Name: n, Optional: mods})
		}
	}
	for _, n := range chordKeys {
		filters = append(filters, key.Filter{Focus: s, Name: n, Required: key.ModShortcut, Optional: key.ModShift | key.ModAlt | key.ModCtrl | key.ModSuper})
	}
	// The secondary modifier's chords (port.ModCtrl: Control on macOS,
	// where the shortcut key is Command; the logo key elsewhere) go to the
	// client too: the presets bind ctrl-G, ctrl-alt-S, ctrl-alt-shift-=...
	// (R86, keys-text). Option alone, or Shift alone, never makes a chord:
	// it types (alt-E then e is é), through the input method as before.
	for _, n := range chordKeys {
		filters = append(filters,
			key.Filter{Focus: s, Name: n, Required: key.ModCtrl, Optional: key.ModShift | key.ModAlt | key.ModSuper | key.ModCommand},
			key.Filter{Focus: s, Name: n, Required: key.ModSuper, Optional: key.ModShift | key.ModAlt | key.ModCtrl | key.ModCommand})
	}
	for {
		if s.short || s.ofMain && closeBegun() {
			return // the last take had to stop, or the close began beside this frame
		}
		ev, ok := s.gtx.Event(filters...)
		if s.up != "" {
			// X11 without detectable auto-repeat sends a held key as a
			// release and a press together: such a release is no key-up
			if ke, isKey := ev.(key.Event); !ok || !isKey || ke.State != key.Press || ke.Name != s.up || runtime.GOOS != "linux" {
				if k, r := mapKey(s.up); k != port.KeyNone {
					s.client.Event(s, port.KeyRelease{Key: k, Rune: r})
				}
			}
			s.up = ""
		}
		if !ok {
			return
		}
		// macOS: a plain key's press (it types, as text) and a key-up the
		// client got no Stroke for pass that one filter only: no mark here.
		if ke, isKey := ev.(key.Event); isKey && runtime.GOOS == "darwin" && modKeyBit(ke.Name) == 0 {
			if ke.State == key.Press && ke.Modifiers&(key.ModCommand|key.ModCtrl|key.ModSuper) == 0 && slices.Contains(shortcutKeys, ke.Name) || ke.State != key.Press && !s.stroked[ke.Name] {
				continue
			}
		}
		isMod := false
		if ke, ok := ev.(key.Event); ok && modKeyBit(ke.Name) != 0 {
			isMod = true
		}
		if !isMod {
			if pe, ok := ev.(pointer.Event); !ok || pe.Kind&(pointer.Move|pointer.Enter|pointer.Leave) == 0 || s.buttonDown {
				s.nonHover = true
			}
		}
		switch ev := ev.(type) {
		case key.FocusEvent:
		case key.Event:
			if !isMod {
				s.gotInput = true
			}
		case pointer.Event:
			// Gio's Cancel is the end of input, not input; nor is a hover
			// (a still pointer, or one moving over the view with no button
			// down, must not keep frames coming: R47.7).
			s.gotInput = s.gotInput || ev.Kind&(pointer.Cancel|pointer.Move|pointer.Enter|pointer.Leave) == 0
		default:
			s.gotInput = true
		}
		switch ev := ev.(type) {
		case key.FocusEvent:
			s.keyFocus = ev.Focus
			s.tellFocus()
		case key.Event:
			s.trace.note("gio key %v %q %v", ev.State, ev.Name, ev.Modifiers) // the modifiers tell a dropped Ctrl (Screen Sharing)
			if bit := modKeyBit(ev.Name); bit != 0 {
				was := s.mods
				if ev.State == key.Press {
					s.mods |= bit
				} else {
					s.mods &^= bit
				}
				if s.mods != was {
					s.client.Event(s, port.Stroke{Key: port.KeyNone, Mods: mapMods(s.mods)})
				}
				continue
			}
			s.mods = ev.Modifiers
			if ev.State != key.Press {
				s.up = ev.Name // told before the next event, unless it is this key's press (X11's pairs)
				delete(s.stroked, ev.Name)
				continue
			}
			if k, r := mapKey(ev.Name); k != port.KeyNone {
				// one form for a chord: shift-= is "+" to AppKit and X11, the
				// client's '=' with Shift (port.BaseKey)
				s.client.Event(s, chord(k, r, mapMods(ev.Modifiers)))
				if runtime.GOOS == "darwin" {
					if s.stroked == nil {
						s.stroked = map[key.Name]bool{}
					}
					s.stroked[ev.Name] = true // until its key-up, or the keyboard changing hands (tellFocus)
				}
			}
		case key.EditEvent:
			s.trace.note("gio key.EditEvent")
			ti.ReplaceText(ev.Range.Start, ev.Range.End, ev.Text)
		case key.CompositionEvent:
			s.trace.note("gio key.CompositionEvent")
			ti.SetMarkedRange(ev.Start, ev.End)
		case key.SelectionEvent:
			s.trace.note("gio key.SelectionEvent")
			ti.SetSelection(ev.Start, ev.End)
		case key.SnippetEvent:
			s.trace.note("gio key.SnippetEvent %d %d", ev.Start, ev.End)
			s.sendSnippet(key.Range(ev))
		case transfer.DataEvent:
			rc := ev.Open()
			b, _ := io.ReadAll(rc)
			rc.Close()
			s.client.Event(s, port.PasteEvent{Text: string(b)})
		case pointer.Event:
			p := port.Point{X: ev.Position.X / s.scale, Y: ev.Position.Y / s.scale}
			m := mapMods(ev.Modifiers)
			if ev.Kind == pointer.Leave {
				s.mods = 0
			} else {
				s.mods = ev.Modifiers
			}
			switch ev.Kind {
			case pointer.Press:
				if s.onPress != nil {
					s.onPress()
				}
				s.buttonDown = true
				s.pressPos, s.pressMods, s.pressTime = p, m, ev.Time
				s.client.Event(s, port.PointerEvent{Kind: port.PointerPress, Pos: p, Mods: m, Clicks: s.clicks.press(ev.Time, p), Time: ev.Time, Button: pressButton(runtime.GOOS, ev.Buttons, m)})
			case pointer.Drag:
				if s.buttonDown {
					s.pressPos, s.pressMods, s.pressTime = p, m, ev.Time
				}
				s.client.Event(s, port.PointerEvent{Kind: port.PointerDrag, Pos: p, Mods: m, Time: ev.Time})
			case pointer.Release:
				s.buttonDown = false
				s.client.Event(s, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Mods: m, Time: ev.Time, Button: mapButton(ev.Buttons)})
			case pointer.Move, pointer.Enter: // hover (R47.7: the comment button); a touch screen sends none
				if !s.buttonDown {
					s.client.Event(s, port.PointerEvent{Kind: port.PointerMove, Pos: p, Mods: m, Time: ev.Time})
				}
			case pointer.Leave:
				if !s.buttonDown {
					s.client.Event(s, port.PointerEvent{Kind: port.PointerLeave, Pos: p, Mods: m, Time: ev.Time})
				}
			case pointer.Cancel:
				s.endPress()
			case pointer.Scroll:
				s.client.Event(s, port.ScrollEvent{Pos: p,
					Delta: port.Point{X: ev.Scroll.X / s.scale, Y: ev.Scroll.Y / s.scale}})
			}
		}
	}
}

// endPress ends a press whose release will not come: Gio cancelled the
// pointer (the view lost the keyboard, or the window its focus, with a
// button down) and then drops the Release. Everything a press starts is
// undone here: the frames asked for while a button is down, and the
// client's own press (a drag selection in progress), which hears the
// release it is owed, at the last place the pointer was seen.
func (s *surface) endPress() {
	if !s.buttonDown {
		return
	}
	s.buttonDown = false
	s.client.Event(s, port.PointerEvent{Kind: port.PointerRelease, Pos: s.pressPos, Mods: s.pressMods, Time: s.pressTime})
}

// setPlatformFocus records whether the platform gives this view the
// keyboard, and reports whether that changed.
func (s *surface) setPlatformFocus(f bool) bool {
	changed := s.platBlurred == f
	s.platBlurred = !f
	if changed && s.onFocus != nil {
		s.onFocus() // whatever Gio's own focus is (none before the first frame)
	}
	return changed
}

// tellFocus sends the client a FocusEvent when its focus has changed.
// For an embedded view the host's window must also be the key window, and
// the view hears what the client hears.
func (s *surface) tellFocus() {
	f := s.keyFocus && !s.platBlurred && (s.hostKey == nil || s.hostKey())
	if f != s.toldFocus {
		s.toldFocus = f
		// macOS: the keys owed are let go (sorted) before the FocusEvent, either
		// way; a late key-up for one of them is then nothing (drain).
		for _, n := range slices.Sorted(maps.Keys(s.stroked)) {
			k, r := mapKey(n)
			s.client.Event(s, port.KeyRelease{Key: k, Rune: r})
		}
		clear(s.stroked)
		if !f {
			s.mods = 0
		}
		s.client.Event(s, port.FocusEvent{Focused: f})
		if s.onFocus != nil {
			s.onFocus()
		}
	} else if !f && s.mods != 0 && s.hostKey != nil && !s.hostKey() {
		// Unfocused embedded view: parent window resigned key while a modifier
		// was held over it (dtvFlagsChanged). Clear s.mods and tell the client
		// so cmd-hover underline and cursor do not stick.
		s.mods = 0
		s.client.Event(s, port.Stroke{Key: port.KeyNone, Mods: 0})
	}
}

// chord is the client's stroke of a key press: a shifted symbol as its
// base key with Shift (port.BaseKey).
func chord(k port.Key, r rune, m port.Mods) port.KeyEvent {
	if k == port.KeyRune && m&port.ModShift != 0 {
		return port.BaseKey(port.KeyEvent{Key: k, Rune: r, Mods: m})
	}
	return port.KeyEvent{Key: k, Rune: r, Mods: m}
}

// shortcutKeys are the keys delivered as port.KeyRune chords: the base keys
// and, as macOS and X11 name a key with Shift held by what it types, the
// shifted symbols (US layout).
var shortcutKeys = func() []key.Name {
	var out []key.Name
	for c := 'A'; c <= 'Z'; c++ {
		out = append(out, key.Name(string(c)))
	}
	for _, c := range "0123456789[]/\\,.;'-=`~!@#$%^&*()_+{}|:\"<>?" {
		out = append(out, key.Name(string(c)))
	}
	return out
}()

// namedKeys is the keys the client gets with any modifiers (drain's filters).
var namedKeys = append([]key.Name{key.NameLeftArrow, key.NameRightArrow, key.NameUpArrow, key.NameDownArrow,
	key.NameHome, key.NameEnd, key.NamePageUp, key.NamePageDown, key.NameDeleteBackward,
	key.NameDeleteForward, key.NameReturn, key.NameEnter, key.NameTab, key.NameEscape}, gioFKeys[:]...)

// modKeys is the bare modifier keys Gio reports on flagsChanged: / key events.
var modKeys = [...]key.Name{key.NameShift, key.NameCtrl, key.NameAlt, key.NameSuper, key.NameCommand}

func modKeyBit(n key.Name) key.Modifiers {
	switch n {
	case key.NameShift:
		return key.ModShift
	case key.NameCtrl:
		return key.ModCtrl
	case key.NameAlt:
		return key.ModAlt
	case key.NameSuper:
		return key.ModSuper
	case key.NameCommand:
		return key.ModCommand
	}
	return 0
}

// gioFKeys is Gio's names of F1..F12, in port.FKeys' order.
var gioFKeys = [12]key.Name{key.NameF1, key.NameF2, key.NameF3, key.NameF4, key.NameF5, key.NameF6,
	key.NameF7, key.NameF8, key.NameF9, key.NameF10, key.NameF11, key.NameF12}

func mapKey(n key.Name) (port.Key, rune) {
	switch n {
	case key.NameLeftArrow:
		return port.KeyLeft, 0
	case key.NameRightArrow:
		return port.KeyRight, 0
	case key.NameUpArrow:
		return port.KeyUp, 0
	case key.NameDownArrow:
		return port.KeyDown, 0
	case key.NameHome:
		return port.KeyHome, 0
	case key.NameEnd:
		return port.KeyEnd, 0
	case key.NamePageUp:
		return port.KeyPageUp, 0
	case key.NamePageDown:
		return port.KeyPageDown, 0
	case key.NameDeleteBackward:
		return port.KeyBackspace, 0
	case key.NameDeleteForward:
		return port.KeyDelete, 0
	case key.NameReturn, key.NameEnter:
		return port.KeyEnter, 0
	case key.NameTab:
		return port.KeyTab, 0
	case key.NameEscape:
		return port.KeyEscape, 0
	}
	if i := slices.Index(gioFKeys[:], n); i >= 0 {
		return port.FKeys[i], 0
	}
	if r, sz := utf8.DecodeRuneInString(string(n)); sz == len(n) && sz > 0 {
		return port.KeyRune, r
	}
	return port.KeyNone, 0
}

// mapMods turns Gio's modifiers into the port's for this build's OS.
func mapMods(m key.Modifiers) port.Mods { return mapModsFor(runtime.GOOS, m) }

// HostMods is the port's modifiers for the physical modifier keys a host
// names (a shortcut it keeps): logo is Cmd on Apple platforms and the Super
// (logo) key elsewhere. It maps them as the view maps the same keys held
// for a key press (mapModsFor), so a host's ctrl-1 off macOS is the
// "cmd-1" the editor receives for it.
func HostMods(shift, ctrl, alt, logo bool) port.Mods {
	return hostModsFor(runtime.GOOS, shift, ctrl, alt, logo)
}

func hostModsFor(goos string, shift, ctrl, alt, logo bool) port.Mods {
	var m key.Modifiers
	for _, b := range [...]struct {
		on bool
		m  key.Modifiers
	}{{shift, key.ModShift}, {ctrl, key.ModCtrl}, {alt, key.ModAlt}} {
		if b.on {
			m |= b.m
		}
	}
	if logo {
		if goos == "darwin" || goos == "ios" {
			m |= key.ModCommand
		} else {
			m |= key.ModSuper
		}
	}
	return mapModsFor(goos, m)
}

// mapModsFor is the one place Gio modifiers become port modifiers, for keys
// and pointer events alike. The port's modifiers are the editor keymap's
// (view.MacKeymap, note 08): port.ModCmd is the primary shortcut modifier
// ("cmd-z"), port.ModCtrl the secondary one (Cocoa's ctrl-a, ctrl-e, ...).
//
// Gio's key.ModShortcut is not a key of its own: it is an alias for
// key.ModCommand on Apple platforms and for key.ModCtrl everywhere else, so
// testing it next to ModCtrl reported Linux's Ctrl as Ctrl+Cmd and no
// "cmd-" binding ever matched there (note 11, "Linux embedding"). Map the
// physical keys instead:
//
//   - darwin: Cmd -> ModCmd, Ctrl -> ModCtrl.
//   - other (linux, windows, ...): Ctrl is the platform's shortcut key, so
//     Ctrl -> ModCmd; Super (the logo key) -> ModCtrl, which keeps every
//     port modifier reachable. ModCommand, which only browsers report, is
//     the primary modifier too.
//
// The goos parameter lets one table test cover every platform on any OS.
func mapModsFor(goos string, m key.Modifiers) port.Mods {
	var o port.Mods
	if m.Contain(key.ModShift) {
		o |= port.ModShift
	}
	if m.Contain(key.ModAlt) {
		o |= port.ModAlt
	}
	if m.Contain(key.ModCommand) {
		o |= port.ModCmd
	}
	if goos == "darwin" || goos == "ios" {
		if m.Contain(key.ModCtrl) {
			o |= port.ModCtrl
		}
		return o
	}
	if m.Contain(key.ModCtrl) {
		o |= port.ModCmd
	}
	if m.Contain(key.ModSuper) {
		o |= port.ModCtrl
	}
	return o
}

// ---------------------------------------------------------------- IME (push-model adapter)

const snippetRadius = 256 // runes around the caret exposed to the IME

func (s *surface) sendSnippet(r key.Range) {
	ti := s.textInput()
	n := ti.Len()
	r.Start, r.End = max(0, min(r.Start, n)), max(0, min(r.End, n))
	if r.Start > r.End {
		r.Start, r.End = r.End, r.Start
	}
	sn := key.Snippet{Range: r, Text: ti.TextForRange(r.Start, r.End)}
	if sn == s.lastSnippet {
		return
	}
	s.lastSnippet = sn
	s.gtx.Execute(key.SnippetCmd{Tag: s, Snippet: sn})
}

func (s *surface) syncIME() {
	s.trace.note("report")
	ti := s.textInput()
	if s.onMarked != nil {
		_, _, marked := ti.MarkedRange()
		s.onMarked(marked)
	}
	a, b := ti.Selection()
	s.sendSnippet(key.Range{Start: min(a, b) - snippetRadius, End: max(a, b) + snippetRadius})
	cmd := key.SelectionCmd{Tag: s, Range: key.Range{Start: a, End: b}}
	if g, ok := ti.CaretGeom(); ok {
		cmd.Caret = key.Caret{Pos: f32.Pt(g.X*s.scale, g.Baseline*s.scale), Ascent: g.Ascent * s.scale, Descent: g.Descent * s.scale}
		if _, _, marked := ti.MarkedRange(); marked {
			cmd.CompositionBounds = image.Rect(int(g.X*s.scale), int((g.Baseline-g.Ascent)*s.scale),
				int(g.X*s.scale)+1, int((g.Baseline+g.Descent)*s.scale))
		}
	}
	if cmd != s.lastSel {
		s.lastSel = cmd
		s.gtx.Execute(cmd)
	}
}

// ---------------------------------------------------------------- port.Host

func (s *surface) Invalidate() {
	s.asked.Store(true)
	switch {
	case s.dispatching: // the frame being built already reflects the event
	case s.inFrame:
		s.gtx.Execute(op.InvalidateCmd{})
	default:
		s.woke.Add(1)
		s.invalidate()
	}
}

// invalidate is Gio's Invalidate of the window, through the gate when it
// has one. Never on the macOS main thread (startWaker).
func (s *surface) invalidate() {
	if s.inval != nil {
		s.inval.do(s.w.Invalidate)
		return
	}
	s.w.Invalidate()
}

// InvalidateAt: a timer of ours, never Gio's (op.InvalidateCmd with At):
// Gio's timer goroutine calls Window.Invalidate outside the gate, and its
// wakeup could outlive the window (wakegate.go).
func (s *surface) InvalidateAt(t time.Time) {
	if s.askAt.IsZero() || t.Before(s.askAt) {
		s.askAt = t
	}
	time.AfterFunc(time.Until(t), func() {
		defer safego.Catch("giosurface: a timed wake", s.reportPanic)
		s.invalidate()
	})
}

func (s *surface) WriteClipboard(t string) {
	switch {
	case s.inFrame:
		s.gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(t))})
	case s.taking:
		// No frame will pass this on, and a cut deletes next. If it cannot
		// be passed on here, nothing after it is taken: a save would write
		// the file without text that is on no clipboard.
		s.short = !copyOut(t)
	}
}

func (s *surface) RequestPaste() {
	if s.inFrame {
		s.gtx.Execute(clipboard.ReadCmd{Tag: s})
	}
}

func (s *surface) SetCursor(c port.Cursor) { s.cursor = c }

func (s *surface) RequestFocus() {
	if s.inFrame {
		s.gtx.Execute(key.FocusCmd{Tag: s})
	}
}
