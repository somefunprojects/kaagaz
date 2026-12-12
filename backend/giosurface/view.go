package giosurface

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"

	"github.com/somefunprojects/kaagaz/backend/giosurface/keyhook"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
)

// This file is the part of an embedded view that needs no platform: what
// the host asked for, what has been applied to the native view, and the
// order things happen in when a view closes. view_darwin.go and
// view_darwin.m are the macOS half, view_linux.go and view_linux.c the X11
// half; README.md is the host's guide.

// KeyPress is one key-down aimed at a view, as ViewOptions.HostKey sees it:
// physical key code, modifiers, repeat flag, and the characters of the key
// under the current layout (see keyhook.Key).
//
// Code is a macOS virtual key code (kVK_*, e.g. 48 for Tab) on every
// platform: on Linux the X keycode is translated to the code of the key at
// the same position (xkeys.go; CodeUnknown if it has none). Mods are the
// physical keys: Cmd is macOS's Cmd key and the logo (Super) key on Linux,
// Ctrl is Ctrl, Option is Option or Alt. They are not the port's modifiers
// (see mapModsFor: on Linux the editor treats Ctrl as its primary key).
type KeyPress = keyhook.Key

// ViewOptions configures NewView. On macOS the callbacks run on the main
// thread. On Linux there is no main thread of the view's: OnFocus runs on
// a goroutine of the package's own (one for all views, in order; so does
// OnHostPress), HostKey and OnFocusOut on the goroutine that reads the
// view's X events, so a host
// whose toolkit has a main thread (Fyne) moves the work there itself.
// OnFocus is called from a loop, never from inside a call the host makes;
// HostKey and OnFocusOut are called from inside the delivery of the key
// event. None of them may wait for the view (do not receive from Done).
type ViewOptions struct {
	// Parent is the host's window: on macOS an NSWindow*, and the view
	// becomes a subview of its content view, above everything the host
	// draws there. On Linux the X11 window id of the host's top-level (with
	// GLFW: glfwGetX11Window; Fyne: driver.X11WindowContext.WindowHandle),
	// and the view becomes a child window of it. The process and the host
	// must use X11 (on a Wayland session, XWayland: see README.md).
	Parent uintptr
	// SystemFonts also loads system fonts (fallback for CJK, emoji, symbols).
	SystemFonts bool
	// OnFocus is told when the editor gains or loses the keyboard, as the
	// platform has it (macOS: the view is first responder of the key
	// window; X11: it has the X input focus). cause says why (FocusCause): a
	// host with a focus model of its own decides by it whether the view's
	// keyboard is the person's newest act (embed/fyne, R46). A loss is
	// always FocusLost.
	OnFocus func(has bool, cause FocusCause)
	// OnFocusOut is called for ctrl-tab (backward: ctrl-shift-tab) pressed
	// in the view; the editor keeps plain Tab for indentation. The view has
	// given the keyboard back to the parent's content view before the call;
	// the host moves its own focus on. If nil, the editor gets the key.
	OnFocusOut func(backward bool)
	// HostKey sees every key-down aimed at the view before the input method
	// and the editor do. Returning true takes the key: the view never sees
	// it, and it is delivered to the parent window instead (macOS: to its
	// content view, key equivalents first, then keyDown:; Linux: the X key
	// event is sent to the parent window), which is where a GLFW host reads
	// its keys; the key-up follows. It is not called while marked text is
	// open: an input method composition keeps every key.
	HostKey func(KeyPress) bool
	// OnHostPress is told of every mouse-button press the person makes in
	// the parent window outside the view: on the host's own widgets,
	// whether or not the host's focus moves for it. It is called on the
	// same queue as OnFocus and in the order the platform saw the two: a
	// press that brings the window back is told before the view's
	// FocusReactivate that follows it. macOS: the application's mouse-downs
	// in the parent's content view, before AppKit dispatches them. X11:
	// XInput2 raw button presses (buttons 1-3 and 8-9, not the wheel),
	// read on the connection that reads the parent's focus, placed by
	// where the pointer is when the press is read; a press is the host's
	// when the pointer is in the parent and not in one of its views.
	OnHostPress func()
	// OnPanic is the owner's report of a panic in this view's code (its
	// goroutine, its wakes, the platform's callbacks for it): R100, the
	// embedded editor's host is told. nil: safego.Unowned. A panic on the
	// view's goroutine also ends the view (Err: ErrPanic).
	OnPanic func(what string, r any, stack []byte)
}

// FocusCause is why the view gained or lost the keyboard (OnFocus).
type FocusCause uint8

const (
	// FocusLost: the view lost the keyboard (to a host widget, Blur, the
	// window manager, another application, the view hidden or ended).
	FocusLost FocusCause = iota
	// FocusPress: a press in the view.
	FocusPress
	// FocusHost: the host's Focus, applied while the window had the
	// keyboard (applied later, as the window becomes active, it is a
	// FocusReactivate: the activation is what moved the keyboard).
	FocusHost
	// FocusKeyboard: the host's Focus asked in answer to a key (macOS: the
	// current event is a key-down; Tab, a shortcut). Linux cannot tell it
	// from FocusHost and reports that.
	FocusKeyboard
	// FocusReactivate: the view, first responder of its window, took the
	// keyboard back as the window became active again (X11: FocusIn on the
	// host's top-level; macOS: the window became key), whatever made it
	// active (alt-tab, the window manager, a click on the host's own
	// widgets). Also the cause when the platform gives no other.
	FocusReactivate
)

func (c FocusCause) String() string {
	switch c {
	case FocusLost:
		return "lost"
	case FocusPress:
		return "press"
	case FocusHost:
		return "host"
	case FocusKeyboard:
		return "keyboard"
	case FocusReactivate:
		return "reactivate"
	}
	return "unknown"
}

var (
	// ErrUnsupported: this platform has no embedded views yet.
	ErrUnsupported = errors.New("giosurface: embedded views are not supported on this platform")
	// ErrNoParent: ViewOptions.Parent is not a window of this application.
	ErrNoParent = errors.New("giosurface: ViewOptions.Parent is not a window of this application")
	// ErrParentClosed: the parent window closed before the view was closed.
	ErrParentClosed = errors.New("giosurface: the parent window closed")
	// ErrNoDisplay: no display is active, so nothing can be drawn (and Gio
	// would crash the process trying).
	ErrNoDisplay = errors.New("giosurface: no active display")
	// ErrGioInternals: this Gio is not the one the embedding was written
	// for (README.md, "Gio internals"): its view cannot be kept away from
	// the host's window, so none is made.
	ErrGioInternals = errors.New("giosurface: Gio's view cannot be embedded safely (Gio internals changed)")
	// ErrNotX11: on Linux, Gio made a Wayland window, which cannot be put
	// inside the host's X11 window. Build with -tags nowayland (the host
	// then runs on XWayland in a Wayland session: README.md).
	ErrNotX11 = errors.New("giosurface: Gio made a Wayland window; embedded views need X11 (build with -tags nowayland)")
	// ErrGioClosed: Gio closed the view's window by itself and gave no
	// reason (none of Close, the parent's closing or a Gio error).
	ErrGioClosed = errors.New("giosurface: Gio closed the view's window")
	// ErrPanic: the view's goroutine ended on a panic (Gio's or this
	// package's). Err wraps it with the *safego.Error (value and stack);
	// the process goes on, and so does every other view.
	ErrPanic = errors.New("giosurface: the view ended on an internal error")
)

// panicked reports a panic in v's code to its owner (ViewOptions.OnPanic).
// A nil v (a callback for a view gone) is the process's.
func (v *View) panicked(what string, r any, stack []byte) {
	if v != nil && v.opt.OnPanic != nil {
		v.opt.OnPanic(what, r, stack)
		return
	}
	safego.Unowned(what, r, stack)
}

// panicErr is the view's error for a panic on its goroutine (ErrPanic).
func panicErr(what string, r any, stack []byte) error {
	display.Logf("internal error in %s: %v\n%s", what, r, display.Lines(stack))
	return fmt.Errorf("%w: %w", ErrPanic, &safego.Error{What: what, Val: r, Stack: stack})
}

// View is an editor surface as a native view inside a host's window. Every
// method may be called from any goroutine, the main thread included, and
// none waits: a call records what is wanted, and it is applied on the main
// thread once the native view exists (at once, when the call is made on the
// main thread and the view exists).
type View struct {
	opt  ViewOptions
	id   uint64
	done chan struct{}
	// closing is closed as soon as the view is asked to close (Close, the
	// parent's closing, finish): what a wait on the view's goroutine selects
	// on, so that no wait outlives Close.
	closing   chan struct{}
	closeOnce sync.Once

	native viewNative   // the platform's view; used on the main thread only
	post   func(func()) // run on the main thread, later (never inside the call)
	onMain func() bool  // is the caller on the main thread?

	mu sync.Mutex
	// Wanted by the host.
	frame     viewRect
	hasFrame  bool
	hidden    bool
	wantFocus bool // Focus() not yet applied, or refused by the platform so far
	restore   bool // the focus wanted is Restore's, not the host's own act
	wantBlur  bool // Blur() not yet applied
	closed    bool
	// focusGen counts what the host said about the keyboard (Focus, Blur,
	// SetHidden(true), Close); focusAsked is its value when the platform was
	// last asked to focus. A refusal puts the wish back only if nothing was
	// said since.
	focusGen, focusAsked uint64
	// Applied to the native view. Written on the main thread.
	attached  bool // the native view is in the parent window
	detached  bool // it has been taken out again, or never will go in
	nFrame    viewRect
	nHasFrame bool
	nHidden   bool
	// cause is why the view is taking the keyboard, noted by the platform
	// when an act it applies moves the keyboard to the view (noteCause); 0
	// (FocusLost): none noted. settle consumes it.
	cause FocusCause
	// lossOwed: a press found the view without the keyboard while the host
	// was last told it has it (notePress); settle tells that loss before the
	// press's gain if no read came between.
	lossOwed bool
	// told is what OnFocus last said (main thread writes; Focused reads).
	told     bool
	finished bool
	err      error

	settling  atomic.Bool              // a settle is queued: one read answers every trigger before it
	hostKey   atomic.Bool              // the parent window is the key window
	wake      atomic.Pointer[func()]   // asks the surface for a frame
	scale     atomic.Uint32            // SetScale's value (math.Float32bits); 0: the platform's
	composing atomic.Bool              // the editor has marked text (Linux: KeyPress.Composing)
	gate      atomic.Pointer[gateHold] // held while Gio creates this view's window
	// surf is the surface the view's goroutine drives, once made
	// (Snapshot); nativeScale the parent window's pixels per point when
	// the view joined it (math.Float32bits; 0: unknown), Snapshot's scale
	// before the view has drawn.
	surf        atomic.Pointer[surface]
	nativeScale atomic.Uint32
	// screenTest, if set, answers onScreen in place of the platform (tests).
	screenTest func() bool
}

// viewRect is a rectangle in points, origin at the top left of the parent
// window's content area.
type viewRect struct{ x, y, w, h float32 }

// viewNative is what the pure state asks of the platform's view. All calls
// are made on the main thread, after the view joined the parent window.
type viewNative interface {
	setFrame(r viewRect)
	// setHidden(true) also gives the keyboard back first: a hidden view
	// must not stay first responder.
	setHidden(hidden bool)
	// focus may be refused (the platform finds the view out of sight, or
	// the window will not hand the keyboard over): the platform then calls
	// focusRefused before it returns, and inSight when a view it refused
	// can be seen again. restore: the focus is Restore's, and the take is
	// reported as FocusReactivate, never as the host's own act.
	focus(restore bool)
	blur() // first responder back to the parent's content view
	// detach gives the keyboard back, takes the view out of the window and
	// lets go of it; Gio then destroys it.
	detach()
	// owns: the view has the keyboard now, read from the platform (never
	// Gio's word, never inferred from what was asked). Called by settle.
	owns() bool
}

// screenNative is a viewNative that can tell whether the platform may draw
// the view now (Gio gets frames for it): its window on screen, not
// minimised or fully covered, the application not hidden, the view and its
// ancestors not hidden. false: no frame will come until that changes. A
// native that cannot tell is taken as on screen (Snapshot). Main thread.
type screenNative interface {
	onScreen() bool
}

type opKind uint8

const (
	opSetFrame opKind = iota + 1
	opHide
	opShow
	opFocus
	opBlur
	opDetach
)

type viewOp struct {
	kind    opKind
	r       viewRect
	restore bool // opFocus: Restore's (the take is the window's activation)
}

func (o viewOp) run(n viewNative) {
	switch o.kind {
	case opSetFrame:
		n.setFrame(o.r)
	case opHide:
		n.setHidden(true)
	case opShow:
		n.setHidden(false)
	case opFocus:
		n.focus(o.restore)
	case opBlur:
		n.blur()
	case opDetach:
		n.detach()
	}
}

type nopNative struct{}

func (nopNative) setFrame(viewRect) {}
func (nopNative) setHidden(bool)    {}
func (nopNative) focus(bool)        {}
func (nopNative) blur()             {}
func (nopNative) detach()           {}
func (nopNative) owns() bool        { return false }

var viewIDs atomic.Uint64

func newView(opt ViewOptions) *View {
	return &View{
		opt:     opt,
		id:      viewIDs.Add(1),
		done:    make(chan struct{}),
		closing: make(chan struct{}),
		native:  nopNative{},
		post:    func(func()) {},
		onMain:  func() bool { return false },
	}
}

// SetFrame places the view: x, y, w, h in points, origin at the top left of
// the parent window's content area. A view stays hidden until its first
// frame is set. An empty frame (no width or no height) hides the view as
// SetHidden(true) does, keyboard included, until a frame with a size comes.
func (v *View) SetFrame(x, y, w, h float32) {
	r := viewRect{finite(x), finite(y), max(0, finite(w)), max(0, finite(h))}
	v.mu.Lock()
	v.frame, v.hasFrame = r, true
	v.mu.Unlock()
	v.sync()
}

func finite(f float32) float32 {
	if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
		return 0
	}
	return f
}

// SetHidden hides or shows the view. A hidden view gets no events and does
// not hold the keyboard: hiding it gives the keyboard back to the parent's
// content view, and drops a Focus not yet applied.
func (v *View) SetHidden(hidden bool) {
	v.mu.Lock()
	v.hidden = hidden
	if hidden {
		v.wantFocus, v.restore = false, false
		v.focusGen++
	}
	v.mu.Unlock()
	v.sync()
}

// Focus gives the view the keyboard (makes it first responder). Asked of a
// view that cannot be seen (hidden, no frame yet or an empty one, placed
// outside the window's content area, or left outside by a window that
// shrank), it is applied when the view can be seen, unless Blur,
// SetHidden(true) or Close comes first.
func (v *View) Focus() {
	v.mu.Lock()
	v.wantFocus, v.wantBlur, v.restore = true, false, false
	v.focusGen++
	v.mu.Unlock()
	v.sync()
}

// Restore gives the view the keyboard back for the host's toolkit, which
// restores its own focus to the view as the host's window becomes active
// again (Fyne's FocusGained on the window's return): not the host's own
// act. It is Focus, except that the take is the window's activation and
// OnFocus reports it as FocusReactivate, so a press the person made on the
// host side to come back wins over it (R46). A Focus not yet applied stays
// the host's.
func (v *View) Restore() {
	v.mu.Lock()
	if !v.wantFocus {
		v.restore = true
	}
	v.wantFocus, v.wantBlur = true, false
	v.focusGen++
	v.mu.Unlock()
	v.sync()
}

// Blur gives the keyboard back to the parent window's content view, if the
// view has it.
func (v *View) Blur() {
	v.mu.Lock()
	v.wantFocus, v.wantBlur, v.restore = false, true, false
	v.focusGen++
	v.mu.Unlock()
	v.sync()
}

// SetScale sets the view's pixels per point (Gio's px per dp) to the
// host's, or back to the platform's with 0. On Linux a view's points are
// the parent window's pixels (SetFrame) and its text size is in dp: Gio
// reads its scale from Xft.dpi once, and a host such as Fyne has its own
// (from the monitor's DPI and its settings). Without SetScale the editor's
// text can be larger or smaller than the host's. macOS ignores it: AppKit
// gives the view its backing scale. Any goroutine.
func (v *View) SetScale(s float32) {
	if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) || s < 0 {
		s = 0
	}
	if v.scale.Swap(math.Float32bits(s)) != math.Float32bits(s) {
		if wake := v.wake.Load(); wake != nil {
			safego.Go("giosurface: a wake", v.panicked, *wake) // not inline: on macOS's main thread Invalidate runs Gio's loop
		}
	}
}

// hostScale is SetScale's value, 0 if none.
func (v *View) hostScale() float32 { return math.Float32frombits(v.scale.Load()) }

// Focused reports whether the editor has the keyboard: what OnFocus last
// said. It follows Focus, a click or the window becoming key by one turn.
func (v *View) Focused() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.told
}

// Close takes the view out of the window and destroys it. It returns at
// once and may be called more than once; Done tells when it is over.
func (v *View) Close() {
	v.mu.Lock()
	v.closed = true
	v.wantFocus, v.wantBlur, v.restore = false, false, false
	v.focusGen++
	v.mu.Unlock()
	v.signalClosing()
	v.sync()
}

// signalClosing wakes whatever waits on the view's behalf. Every place that
// sets closed calls it.
func (v *View) signalClosing() { v.closeOnce.Do(func() { close(v.closing) }) }

// Done is closed once Gio has destroyed the view and the loop that drove it
// has returned: after that the client is never called again.
func (v *View) Done() <-chan struct{} { return v.done }

// Err is nil for a view that is alive or was closed by Close. Otherwise it
// says why the view ended or never appeared: ErrUnsupported, ErrNoParent,
// ErrParentClosed, ErrNoDisplay, ErrGioInternals, ErrNotX11, Gio's error
// (a GPU context that cannot be made or is lost), or ErrGioClosed.
func (v *View) Err() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.err
}

// OnMainThread reports whether the caller is on the platform's UI main thread
// (macOS: [NSThread isMainThread]; false elsewhere).
func (v *View) OnMainThread() bool { return v.onMain() }

// sync applies what is wanted: now when on the main thread, else soon.
func (v *View) sync() {
	if v.onMain() {
		v.apply()
		return
	}
	v.post(v.apply)
}

// apply brings the native view to the wanted state, then has the owner of
// the keyboard read (settle) in a turn of its own. Main thread. The lock is
// not held while the platform is called: a native call can run Gio, which
// hands events to the surface's goroutine and waits for it.
func (v *View) apply() {
	for _, op := range v.plan() {
		op.run(v.native)
	}
	v.focusMoved()
}

// plan lists the native calls that bring the view from its applied state to
// the wanted one, and records them as applied. Main thread. Frame, hidden,
// blur and detach cannot be refused by the platform; focus can, and then
// focusRefused takes the record back.
func (v *View) plan() []viewOp {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.attached || v.detached {
		return nil // not in the window yet (captured comes), or gone
	}
	if v.closed {
		v.detached = true
		return []viewOp{{kind: opDetach}}
	}
	var ops []viewOp
	// A view nobody can see is hidden natively, which also gives the
	// keyboard back: hidden by the host, not placed yet, or of no size.
	hide := v.hidden || !v.hasFrame || v.frame.w <= 0 || v.frame.h <= 0
	if hide && !v.nHidden { // hide before moving: no flash at the new place
		ops = append(ops, viewOp{kind: opHide})
		v.nHidden = true
	}
	if v.hasFrame && (!v.nHasFrame || v.nFrame != v.frame) {
		ops = append(ops, viewOp{kind: opSetFrame, r: v.frame})
		v.nFrame, v.nHasFrame = v.frame, true
	}
	if !hide && v.nHidden {
		ops = append(ops, viewOp{kind: opShow})
		v.nHidden = false
	}
	if v.wantBlur {
		ops = append(ops, viewOp{kind: opBlur})
		v.wantBlur = false
	}
	if v.wantFocus && !hide {
		ops = append(ops, viewOp{kind: opFocus, restore: v.restore})
		v.wantFocus = false
		v.focusAsked = v.focusGen
	}
	return ops
}

// focusRefused is called by the platform, on the main thread, from inside
// focus(): the view did not get the keyboard. The wish stays, unless the
// host has said something else about the keyboard since; it is asked again
// at every apply, and the platform calls inSight when that can succeed.
func (v *View) focusRefused() {
	v.mu.Lock()
	if v.focusAsked == v.focusGen && !v.closed {
		v.wantFocus = true
	}
	v.mu.Unlock()
}

// inSight is called by the platform, on the main thread and not from inside
// a call of viewNative, when a view whose focus it refused can be seen again
// with no call from the host (the window grew).
func (v *View) inSight() { v.apply() }

// captured is called on the main thread when the platform has taken Gio's
// new view. It reports whether the view should go into the parent window;
// false (Close came first) means: let go of it at once. The native view
// joins the window hidden; apply then places and shows it.
func (v *View) captured() (keep bool) {
	v.gate.Load().release()
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		v.detached = true
		return false
	}
	v.attached, v.nHidden = true, true
	return true
}

// parentGone is called on the main thread when the parent window closes or
// is found gone: the view closes with it.
func (v *View) parentGone() {
	v.mu.Lock()
	if !v.closed {
		v.closed = true
		if v.err == nil {
			v.err = ErrParentClosed
		}
	}
	v.mu.Unlock()
	v.signalClosing()
	v.apply()
}

// isClosed reports whether Close (or the parent's closing) has been asked.
func (v *View) isClosed() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.closed
}

// noteCause records why the platform is moving the keyboard to the view,
// before it moves it: a press, a host call or a key replaces what was
// noted; a reactivation never replaces one of those (a click into an
// inactive window's view both activates the window and presses the view).
// It returns what was noted before, for undoNote. Main thread.
func (v *View) noteCause(c FocusCause) (prev FocusCause) {
	v.mu.Lock()
	defer v.mu.Unlock()
	prev = v.cause
	if c != FocusReactivate || v.cause == FocusLost {
		v.cause = c
	}
	return prev
}

// notePress notes a press in the view as the cause of the keyboard it is
// about to get. When the host was last told the view has the keyboard and
// the platform says it has not (a Blur or a steal not yet read: the main
// loop is behind), that loss is owed: the next read tells it before the
// gain. Without it the read after the press finds the view owning, as last
// told, and tells nothing: the press is lost and the host never claims its
// focus for the view (the macOS guest: a click on the terminal, then one on
// the editor while the main loop was still drawing). Only for a press: a
// host call is the host's own act, and a loss told late would break "a
// state the platform holds as it is told" for every other report. Main
// thread, before the platform dispatches the press.
func (v *View) notePress() {
	own := v.native.owns()
	v.mu.Lock()
	if v.told && !own {
		v.lossOwed = true
	}
	v.mu.Unlock()
	v.noteCause(FocusPress)
}

// undoNote puts back what noteCause replaced: the platform did not move the
// keyboard after all.
func (v *View) undoNote(prev FocusCause) {
	v.mu.Lock()
	v.cause = prev
	v.mu.Unlock()
}

// clearCause forgets a noted cause: the keyboard went away from the window
// or the view (the window resigned, Blur, hidden), so a take noted before
// is no longer what a later gain is for.
func (v *View) clearCause() { v.undoNote(FocusLost) }

// focusMoved: the keyboard may have moved in v's window (the platform's or
// Gio's word changed, the window was (de)activated, a focus event or press).
// It may have moved from or to any view there, which may hear nothing of
// it (a view taken from before its first frame): every view of the window
// reads the platform (settle), once for every trigger since its last read.
// Only a trigger. Any goroutine.
func (v *View) focusMoved() {
	for _, o := range append(viewsOf(v.opt.Parent), v) {
		if !o.settling.Swap(true) {
			o.post(o.settle)
		}
	}
}

// settle reads who has the keyboard from the platform (viewNative.owns)
// and tells the host (OnFocus) when that differs from what it was told
// last: each change once, in order, a state the platform holds as it is
// told (save one case: a loss a press found, told just before that
// press's gain, notePress). A gain carries the cause noted since the last settle
// (FocusReactivate if none); a settle that finds the view owning or not
// owning the keyboard consumes it either way, so a cause never outlives the
// act it was noted for. Main thread, in a turn of its own (posted after
// every applied op, platform focus event and window (de)activation).
func (v *View) settle() {
	v.settling.Store(false)
	v.mu.Lock()
	live := v.attached && !v.detached && !v.finished
	v.mu.Unlock()
	own := live && v.native.owns()
	v.mu.Lock()
	cause := v.cause
	v.cause = FocusLost
	owed := v.lossOwed
	v.lossOwed = false
	if own == v.told {
		if !own || !owed {
			v.mu.Unlock()
			return
		}
		// A press found the view without the keyboard (owed) and gave it
		// back before this read: both are told, the loss first, so the
		// press is heard (R45, R46) rather than nothing.
		v.mu.Unlock()
		if cb := v.opt.OnFocus; cb != nil {
			cb(false, FocusLost)
			cb(true, cause)
		}
		return
	}
	v.told = own
	switch {
	case !own:
		cause = FocusLost
	case cause == FocusLost:
		cause = FocusReactivate
	}
	v.mu.Unlock()
	if cb := v.opt.OnFocus; cb != nil {
		cb(own, cause)
	}
}

// hostPressed tells the host of a press on its side of the window
// (OnHostPress), on the queue OnFocus reports go through. Any goroutine;
// on Linux, the host connection's reader, so that it is queued before the
// focus change it read after it.
func (v *View) hostPressed() {
	v.mu.Lock()
	done := v.finished || v.closed
	v.mu.Unlock()
	if cb := v.opt.OnHostPress; cb != nil && !done {
		v.post(cb)
	}
}

// finish ends the view: called once the loop that drove it has returned, or
// when it could not start. The host hears OnFocus(false) if it last heard
// true, then Done closes.
func (v *View) finish(err error) {
	v.mu.Lock()
	if v.finished {
		v.mu.Unlock()
		return
	}
	v.finished, v.closed, v.detached = true, true, true
	if v.err == nil {
		v.err = err
	}
	v.mu.Unlock()
	v.signalClosing()
	v.gate.Load().release()
	v.focusMoved() // a loss, if a gain was told
	close(v.done)
}

// macOS virtual key code of Tab.
const keyCodeTab = 48

// keyDown decides a key-down aimed at this view, before the input method
// and the editor see it. Main thread, inside the delivery of the event.
func (v *View) keyDown(k KeyPress) keyhook.Decision {
	if k.Composing { // keyhook rule 5: an open composition keeps every key
		return keyhook.Pass
	}
	if v.opt.HostKey != nil && v.opt.HostKey(k) {
		return keyhook.ToHost
	}
	if v.opt.OnFocusOut != nil && k.Code == keyCodeTab && k.Mods&(keyhook.Ctrl|keyhook.Cmd|keyhook.Option) == keyhook.Ctrl {
		v.Blur()
		v.opt.OnFocusOut(k.Mods&keyhook.Shift != 0)
		return keyhook.Consume
	}
	return keyhook.Pass
}

// ---------------------------------------------------------------- window gate

// windowGate lets one Gio window be created at a time. Gio makes a window
// asynchronously on the main thread and offers no way to tell which request
// a new window answers; with one creation in flight, the next new Gio
// window is the one being waited for.
var windowGate = make(chan struct{}, 1)

type gateHold struct{ once sync.Once }

func acquireWindowGate() *gateHold {
	windowGate <- struct{}{}
	return new(gateHold)
}

// acquireWindowGateOr waits for the gate until cancel is closed; it then
// returns nil. A view waits with this: Close must not depend on when some
// other window draws its first frame.
func acquireWindowGateOr(cancel <-chan struct{}) *gateHold {
	select {
	case windowGate <- struct{}{}:
		return new(gateHold)
	case <-cancel:
		return nil
	}
}

// release lets the next creation start. It may be called more than once,
// from any goroutine, and on a nil hold.
func (g *gateHold) release() {
	if g != nil {
		g.once.Do(func() { <-windowGate })
	}
}
