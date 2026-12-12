//go:build linux && !android

package giosurface

/*
#cgo pkg-config: x11 xi xkbcommon
#cgo LDFLAGS: -ldl -lpthread
#include <stdlib.h>
#include "view_linux.h"
*/
import "C"

import (
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/app"
	"gioui.org/unit"

	"github.com/somefunprojects/kaagaz/backend/giosurface/keyhook"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
)

// The X11 view: Gio's window, made on Gio's own connection, becomes a child
// window of the host's top-level (view_linux.c says how it is taken before
// it is ever shown). The host's own connection, opened here, places, maps
// and focuses it. Note 11, "Linux embedding, 2026-11-20", has the findings
// this follows.
//
// Threads. There is no main thread to run on: every native call goes
// through one goroutine of this package (postMain), in order, which is
// what View calls "the main thread" on Linux. Gio runs each view's window
// on the view's own goroutine (run below): its events, and so the key hook
// (HostKey, OnFocusOut), arrive there.

var lx struct {
	once sync.Once
	ok   bool

	mu      sync.Mutex
	byID    map[uint64]*View // views until they end; view_linux.c names them by id
	watched map[uintptr]bool // parents whose events the host connection reads

	// hostDead: the host loop stopped on a panic (R100, front's ruling:
	// the X11 focus tracking is dead for the process, report and run); a
	// new view starts it fresh (NewView).
	hostDead atomic.Bool
}

// hostLoopDied is the host loop's handler: focus tracking is absent until
// a new view starts the loop again.
func hostLoopDied(what string, r any, stack []byte) {
	if lx.hostDead.CompareAndSwap(false, true) {
		safego.ServiceDown("X11 focus tracking", what, r, stack)
	}
}

// mainQueuePanicked: one call posted to the main queue panicked. The queue
// goes on (a dead queue would leave every later post, and what waits on
// it, hanging): reported as the X11 main queue's, once per call.
func mainQueuePanicked(what string, r any, stack []byte) {
	safego.ServiceDown("the X11 main queue", what, r, stack)
}

// firstOf: postMain's goroutine only. The view that keeps the keyboard in
// each parent window while that window is active (AppKit's first
// responder): at most one per parent, by construction. focus makes a view
// it; blur, hide and detach of that view end it (the host's acts: Blur, a
// click on a host widget the host reports with Blur, ctrl-tab); a FocusIn on
// the parent gives the keyboard back to it alone, whoever moved the focus
// there (a window manager's activation, a click on the title, alt-tab).
var firstOf = map[uintptr]*linuxView{}

// activeSeen: postMain's goroutine only. Whether each parent has the
// keyboard as the host connection's events have it so far (its FocusIn and
// FocusOut, read in the server's order with the person's presses), not as
// the server has it now: a Focus handled before the FocusIn of an
// activation that already happened is part of that activation (focus).
// It starts from whether the X focus is in the parent (watch) and answers
// only for activations that send the parent a FocusIn: without a window
// manager a parent is also active while nobody has the keyboard
// (PointerRoot, None, the root), which it reaches with no FocusIn and
// leaves with no FocusOut (another client taking the focus sends it only
// NotifyPointer events); that is read from the server when asked
// (dtx_active_unowned), never remembered here, not even as the start
// (Linux reviews 7 and 8).
var activeSeen = map[uintptr]bool{}

// setFirst makes n its parent's first responder; dropFirst ends the parent's.
// view_linux.c is told (dtx_hold): while a view is first responder, a focus
// bounce through the host's window is kept from Gio.
func setFirst(n *linuxView) {
	if old := firstOf[n.parent]; old != nil && old != n {
		old.hold(false)
	}
	firstOf[n.parent] = n
	n.hold(true)
}

func dropFirst(parent uintptr) {
	if n := firstOf[parent]; n != nil {
		delete(firstOf, parent)
		n.hold(false)
	}
}

// viewPanic is the report of a panic in a platform callback for view id:
// that view's owner's, or the process's once the view is gone.
func viewPanic(id uint64) func(what string, r any, stack []byte) {
	lx.mu.Lock()
	v := lx.byID[id]
	lx.mu.Unlock()
	return v.panicked
}

func initX() bool {
	lx.once.Do(func() {
		lx.ok = C.dtx_init() != 0
		lx.byID, lx.watched = map[uint64]*View{}, map[uintptr]bool{}
		if lx.ok {
			safego.Go("giosurface: the X11 host loop", hostLoopDied, hostLoop) // a panic ends the focus tracking, reported, not the process
		}
	})
	return lx.ok
}

// NewView starts an editor surface as a child window of the X11 window
// opt.Parent and returns at once; the view appears there shortly after,
// hidden until SetFrame places it. See README.md for the host's side.
func NewView(client port.Client, opt ViewOptions) *View {
	v := newView(opt)
	n := &linuxView{v: v, parent: opt.Parent}
	v.native = n
	v.post = postMain
	v.onMain = func() bool { return false }
	if opt.Parent == 0 {
		v.finish(ErrNoParent)
		return v
	}
	if err := gioWindowFields(); err != nil {
		v.finish(err) // Gio's end could not be read (gio_internals.go)
		return v
	}
	if !initX() {
		v.finish(ErrNoDisplay)
		return v
	}
	if lx.hostDead.CompareAndSwap(true, false) { // focus tracking a panic stopped starts fresh with a new view
		safego.Go("giosurface: the X11 host loop", hostLoopDied, hostLoop)
	}
	lx.mu.Lock()
	lx.byID[v.id] = v
	lx.mu.Unlock()
	safego.Go("giosurface: the view's goroutine", v.panicked, func() { n.run(client) })
	return v
}

// linuxView is the native half of one view.
type linuxView struct {
	v      *View
	parent uintptr

	// Gio's window, once captured. Gio's display is never held here:
	// view_linux.c keeps it by the view's id and forgets it when Gio closes
	// it (gios), which is before Gio says so (Linux fix 9).
	mu  sync.Mutex
	win uintptr

	// The view's goroutine only (the key hook):
	keys xKeys

	// postMain's goroutine only (bounced):
	bounceAt time.Time
	bounces  int

	endOnce sync.Once
}

// end is the view's one end on this side, whatever ended it (detach, Gio
// closing its window by itself or failing, the window never taken): run
// once. view_linux.c forgets the view's window (an X window id is reused by
// later views), and the view stops being its parent's first responder.
func (n *linuxView) end() {
	n.endOnce.Do(func() {
		C.dtx_forget(C.uint64_t(n.v.id))
		postMain(func() {
			if firstOf[n.parent] == n {
				delete(firstOf, n.parent)
			}
		})
	})
}

func (n *linuxView) run(client port.Client) {
	v := n.v
	var err error
	defer func() {
		C.dtx_disarm(C.uint64_t(v.id))
		n.end() // also when Gio ended the view by itself: no detach then
		lx.mu.Lock()
		delete(lx.byID, v.id)
		lx.mu.Unlock()
		C.dtx_drop_gio(C.uint64_t(v.id))
		if err == nil && !v.isClosed() {
			// Nobody asked for the end and Gio gave no reason: still one.
			err = ErrGioClosed
		}
		v.finish(err)
	}()
	defer safego.Catch("giosurface: the view", func(what string, r any, stack []byte) {
		err = panicErr(what, r, stack)
		v.panicked(what, r, stack) // the owner is told (embed stops the editor)
	})
	// Gio makes its window inside the first Window.Event, on this
	// goroutine: on this thread, which the capture is armed for
	// (view_linux.c, dtx_arm). Nothing else runs on a locked thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !n.watch() {
		err = ErrNoParent
		return
	}
	gate := acquireWindowGateOr(v.closing)
	if gate == nil {
		return // closed while another window was being created
	}
	v.gate.Store(gate)
	defer gate.release()
	if v.isClosed() {
		return
	}
	C.dtx_arm(C.uint64_t(v.id), C.Window(n.parent))

	w := new(app.Window)
	w.Option(app.Size(unit.Dp(200), unit.Dp(200)))
	s := &surface{w: w, client: client, renderer: newRenderer(v.opt.SystemFonts), gate: gate, report: v.panicked}
	s.platBlurred = true // no keyboard until X gives the window the focus
	s.onFocus = v.focusMoved
	s.hostScale = v.hostScale
	s.onPress = n.clicked
	s.onMarked = v.composing.Store
	s.onView = n.viewEvent
	wake := w.Invalidate
	v.wake.Store(&wake)
	v.surf.Store(s)
	err = s.run()
}

// watch checks that the parent is a window and has the host connection
// follow its focus and life.
func (n *linuxView) watch() bool {
	lx.mu.Lock()
	defer lx.mu.Unlock()
	if lx.watched[n.parent] {
		return true
	}
	w := C.dtx_watch_parent(C.Window(n.parent))
	if w == 0 {
		return false
	}
	lx.watched[n.parent] = true
	parent, active := n.parent, w == 2 // the X focus is in it: not "nobody owns it"
	postMain(func() {
		if _, ok := activeSeen[parent]; !ok { // no focus event of it handled yet
			activeSeen[parent] = active
		}
	})
	return true
}

// viewEvent: Gio reports its platform view. Only an X11 window can be
// embedded; an invalid event means Gio is about to close its connection.
func (n *linuxView) viewEvent(e app.ViewEvent) error {
	x, ok := e.(app.X11ViewEvent)
	switch {
	case !ok && e.Valid():
		return ErrNotX11
	case !ok:
		return errViewEnded
	case !x.Valid():
		// Gio has destroyed its window and closed its display (view_linux.c
		// forgot it then: gios).
		if h := testInvalidView.Load(); h != nil {
			(*h)(n)
		}
		return errViewEnded
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.win == 0 || uintptr(x.Window) != n.win {
		return ErrGioInternals // the window Gio made was not the one taken
	}
	return nil
}

// dtxGoCaptured: Gio's window was taken for view id; inParent says whether
// it went into the parent (no: the parent was destroyed meanwhile). Gio's
// goroutine, inside its XMapWindow.
//
//export dtxGoCaptured
func dtxGoCaptured(id C.uint64_t, win C.Window, inParent C.int) {
	defer safego.Catch("giosurface: dtxGoCaptured (a callback from C)", viewPanic(uint64(id))) // R100: never into the X threads or the host
	lx.mu.Lock()
	v := lx.byID[uint64(id)]
	lx.mu.Unlock()
	if v == nil {
		C.dtx_forget(id)
		return
	}
	n := v.native.(*linuxView)
	n.mu.Lock()
	n.win = uintptr(win)
	n.mu.Unlock()
	if inParent == 0 {
		v.gate.Load().release()
		v.parentGone()
	}
	if !v.captured() {
		n.end()
		n.closeGio()
		return
	}
	postMain(v.apply)
}

// closeGio asks Gio to close its window (view_linux.c, dtx_close_of) and
// wakes its loop to read the request. false: Gio had closed its display
// already (nothing asked).
func (n *linuxView) closeGio() bool {
	done := C.dtx_close_of(C.uint64_t(n.v.id)) != 0
	if wake := n.v.wake.Load(); wake != nil {
		(*wake)()
	}
	return done
}

// gioKeys selects the keys on Gio's window or not (view_linux.c,
// dtx_keys_of). postMain's goroutine: a call on Gio's display from outside
// Gio's thread, so Gio's loop is woken after it (view_linux.c, "Gio's
// display from another thread"). false: Gio had closed its display already
// (nothing done).
func (n *linuxView) gioKeys(on bool) bool {
	c := C.int(0)
	if on {
		c = 1
	}
	done := C.dtx_keys_of(C.uint64_t(n.v.id), c) != 0
	n.wakeGio()
	return done
}

// testInvalidView, when set (tests only), runs on the view's goroutine as
// Gio reports its window gone (the invalid ViewEvent), before the view
// ends: Gio has closed its display by then, and the view is still alive to
// postMain's calls (Linux fix 9).
var testInvalidView atomic.Pointer[func(n *linuxView)]

func px(f float32) C.int { return C.int(math.Round(float64(f))) }

// The viewNative calls, on postMain's goroutine. Frames are in the
// parent's pixels.

func (n *linuxView) setFrame(r viewRect) {
	C.dtx_place(C.Window(n.win), px(r.x), px(r.y), px(r.w), px(r.h))
}

func (n *linuxView) setHidden(h bool) {
	if h {
		n.blur()
		C.dtx_map(C.Window(n.win), 0)
		return
	}
	C.dtx_map(C.Window(n.win), 1)
}

// focus: the view keeps the keyboard from now on. X gives it now if the
// host's window is active, else when it becomes so (hostEvent). A window
// that cannot be seen (its parent unmapped) cannot take the focus: refused,
// and asked again when the parent is mapped.
//
// Its cause is FocusHost when the host connection has seen the window
// active, or when, with no window manager, nobody has the keyboard to
// itself now (dtx_active_unowned: an activation that sends no FocusIn, so
// none is pending to claim this take); otherwise the window became active,
// if it is, by an activation whose FocusIn this goroutine has not handled
// yet (the two come on different connections: a toolkit that calls Focus
// because its window came back can be heard first), and the keyboard it
// moves is that activation's: FocusReactivate, as the FocusIn's own take
// would report. Restore's (restore) is always FocusReactivate: the host's
// toolkit gives its focus back as the window returns, which is the
// activation's act, whichever goroutine hears of it first.
func (n *linuxView) focus(restore bool) {
	if C.dtx_viewable(C.Window(n.win)) == 0 {
		n.v.focusRefused()
		return
	}
	setFirst(n)
	cause := FocusHost
	if restore || !activeSeen[n.parent] && C.dtx_active_unowned() == 0 {
		cause = FocusReactivate
	}
	n.take(cause)
}

// take gives the view the X focus if its window is active. If it cannot
// have it now, Gio is told so (settle): a bounce kept from it is over. The
// check and the take are one step for the server (view_linux.c, dtx_take):
// a focus moved to another window meanwhile is not taken from it.
//
// cause is why (OnFocus): noted before the take, since Gio may read the
// FocusIn and report before dtx_take returns, and undone if the view does
// not get the focus now. A first responder that gets it only when its
// window becomes active gets it from focusIn, as a FocusReactivate.
func (n *linuxView) take(cause FocusCause) {
	defer settleWindow(n.parent) // the keyboard may have moved, from a sibling too
	if C.dtx_viewable(C.Window(n.win)) == 0 || C.dtx_parent_active(C.Window(n.parent)) == 0 {
		n.settle()
		return
	}
	if C.dtx_has_focus(C.Window(n.win)) != 0 {
		return
	}
	n.gioKeys(true) // before the focus: a key typed at once is the view's
	prev := n.v.noteCause(cause)
	if C.dtx_take(C.Window(n.win), C.Window(n.parent)) != 1 {
		n.v.undoNote(prev)
		n.gioKeys(false) // its FocusIn, which also selects them, does not come
		n.settle()
		return
	}
	// The X focus is in the parent now, by this take: the FocusIn it sends
	// the parent is this act, not an activation still to be read (a Focus
	// handled before it is a host call). Not remembered from "nobody owns
	// the keyboard", which the parent leaves with no FocusOut (activeSeen).
	activeSeen[n.parent] = true
}

// hold tells view_linux.c whether the view is first responder; settle that
// it does not have the keyboard now. Either may hand Gio a FocusOut kept
// from it, which its loop reads when woken.
func (n *linuxView) hold(on bool) {
	c := C.int(0)
	if on {
		c = 1
	}
	if C.dtx_hold(C.uint64_t(n.v.id), c) != 0 {
		n.wakeGio()
	}
}

// owns: the view has the X input focus (so its top-level is active), now.
func (n *linuxView) owns() bool {
	n.mu.Lock()
	w := n.win
	n.mu.Unlock()
	return w != 0 && C.dtx_has_focus(C.Window(w)) != 0
}

// settleWindow has every view of parent read who has the keyboard again
// (View.settle), after what is queued now. Any goroutine.
func settleWindow(parent uintptr) {
	for _, v := range viewsOf(parent) {
		v.focusMoved()
	}
}

// viewsOf: the views of parent that have not ended. Any goroutine.
func viewsOf(parent uintptr) (vs []*View) {
	lx.mu.Lock()
	defer lx.mu.Unlock()
	for _, v := range lx.byID {
		if v.native.(*linuxView).parent == parent {
			vs = append(vs, v)
		}
	}
	return vs
}

func (n *linuxView) settle() {
	if C.dtx_settle(C.uint64_t(n.v.id)) != 0 {
		n.wakeGio()
	}
}

func (n *linuxView) wakeGio() {
	if wake := n.v.wake.Load(); wake != nil {
		(*wake)()
	}
}

// bounced counts a focus taken back from the first responder by someone
// else; true when that happens so often that it is a fight (a window manager
// that puts the focus back on the client window whenever the view takes it:
// sway's did, with views made at the root), which the view then gives up.
// A safety valve, not the rule: a click or an activation bounces once.
func (n *linuxView) bounced() bool {
	now := time.Now()
	if now.Sub(n.bounceAt) > time.Second {
		n.bounceAt, n.bounces = now, 0
	}
	n.bounces++
	return n.bounces > 10
}

func (n *linuxView) blur() {
	n.v.clearCause()
	if firstOf[n.parent] == n {
		dropFirst(n.parent)
	}
	// The focus first (dtx_give returns once the server has moved it), then
	// the keys off at once (the FocusOut that also does it comes later): a
	// key typed in between goes to the host's window, never to a view that
	// no longer reads keys.
	C.dtx_give(C.Window(n.win), C.Window(n.parent))
	n.gioKeys(false)
}

func (n *linuxView) detach() {
	n.blur()
	C.dtx_map(C.Window(n.win), 0)
	n.end()
	n.closeGio()
}

// clicked: a press in the view (the view's goroutine). X never moves the
// keyboard on a click; AppKit makes a clicked view first responder, and so
// does this.
func (n *linuxView) clicked() {
	postMain(func() {
		v := n.v
		v.mu.Lock()
		ok := v.attached && !v.detached && !v.nHidden && !v.closed
		v.mu.Unlock()
		switch {
		case !ok:
		case firstOf[n.parent] != n:
			setFirst(n)
			n.take(FocusPress)
		default:
			n.take(FocusPress) // it is first responder; the keyboard may be elsewhere
		}
	})
}

// viewOf: the native half of view id, until the view ends.
func viewOf(id C.uint64_t) *linuxView {
	lx.mu.Lock()
	v := lx.byID[uint64(id)]
	lx.mu.Unlock()
	if v == nil {
		return nil
	}
	return v.native.(*linuxView)
}

// dtxGoHeld: Gio's goroutine has just read a FocusOut to the host's window
// that view_linux.c holds back from it. The host connection may have settled
// the view before Gio read it (Gio busy in a frame): decided again now, from
// the X focus as it is, by the one who decides it (postMain): the first
// responder takes the keyboard back if its window has it, else Gio is given
// the FocusOut (settle); a view no longer first responder is given it.
//
//export dtxGoHeld
func dtxGoHeld(id C.uint64_t) {
	defer safego.Catch("giosurface: dtxGoHeld (a callback from C)", viewPanic(uint64(id))) // R100: never into the X threads or the host
	n := viewOf(id)
	if n == nil {
		return
	}
	postMain(func() {
		if firstOf[n.parent] == n {
			n.take(FocusReactivate) // the focus bounced through the host's window and comes back
		} else {
			n.settle()
			n.v.focusMoved()
		}
	})
}

//export dtxGoKey
func dtxGoKey(id C.uint64_t, keycode, state C.uint, chars *C.char, nchars C.int, t C.uint64_t, release C.int) C.int {
	defer safego.Catch("giosurface: dtxGoKey (a callback from C)", viewPanic(uint64(id))) // R100: never into the X threads or the host
	n := viewOf(id)
	if n == nil {
		return 0
	}
	var d keyhook.Decision
	if release != 0 {
		d = n.keys.release(uint32(keycode), uint64(t))
	} else {
		d = n.keys.press(uint32(keycode), uint32(state), C.GoStringN(chars, nchars), uint64(t), n.v.composing.Load(), n.v.keyDown)
	}
	switch d {
	case keyhook.Consume:
		return 1
	case keyhook.ToHost:
		return 2
	}
	return 0
}

// ---------------------------------------------------------------- the host connection

// X event types, focus details and modes (X.h).
const (
	xFocusIn        = 9
	xFocusOut       = 10
	xDestroyNotify  = 17
	xMapNotify      = 19
	xNotifyInferior = 2
	xNotifyPointer  = 5
	xNotifyGrab     = 1
	xNotifyUngrab   = 2
	xHostPress      = C.DTX_HOST_PRESS // view_linux.c: a press in a parent outside its views
)

// hostLoop reads the parents' events on the host connection.
func hostLoop() {
	for {
		var typ, detail, mode C.int
		var win C.Window
		if C.dtx_next_event(100, &typ, &win, &detail, &mode) == 0 {
			continue
		}
		t, w := int(typ), uintptr(win)
		// A FocusIn that moves the focus: Normal, or WhileGrabbed (a window
		// manager's alt-tab sets the focus under its keyboard grab). Grab and
		// Ungrab only say a grab began or ended (GLFW ignores them too).
		focus := t == xFocusIn || t == xFocusOut
		if focus && (int(detail) == xNotifyPointer || int(mode) == xNotifyGrab || int(mode) == xNotifyUngrab) {
			continue
		}
		switch {
		case t == 0:
		case t == xHostPress:
			// Queued now, on this goroutine, before the focus change read
			// after it (OnHostPress and OnFocus share postMain).
			hostPress(w)
		case t == xFocusIn:
			back := int(detail) == xNotifyInferior
			postMain(func() { focusIn(w, back); settleWindow(w) })
		case t == xFocusOut && int(detail) != xNotifyInferior:
			// The keyboard left the host's window.
			postMain(func() { focusOut(w); settleWindow(w) })
		case t == xFocusOut:
			// Inferior: it went into one of the window's children (a view).
			settleWindow(w)
		case !focus:
			postMain(func() { hostEvent(t, w) })
		}
	}
}

// focusIn: the host's window has the keyboard (again). Its first
// responder takes it back, whoever moved it there: the window manager
// (activation, alt-tab, a click on the title or in the client, which
// openbox answers by focusing the client window) or the host's toolkit
// (GLFW's glfwFocusWindow without a window manager). back: it came from
// inside the window, from the view itself; Gio never heard it go (see
// view_linux.c, focus_filter). Only the host's own act ends the first
// responder (blur), and it does so before it moves the focus. postMain's
// goroutine.
func focusIn(parent uintptr, back bool) {
	activeSeen[parent] = true
	n := firstOf[parent]
	if n == nil {
		return
	}
	if back && C.dtx_has_focus(C.Window(n.win)) == 0 && n.bounced() {
		dropFirst(parent)
		n.gioKeys(false)
		return
	}
	n.take(FocusReactivate)
}

// focusOut: the keyboard left the host's window. Its first responder stays
// (it takes the keyboard back with the window) but does not have it now.
func focusOut(parent uintptr) {
	activeSeen[parent] = false
	if n := firstOf[parent]; n != nil && C.dtx_parent_active(C.Window(parent)) == 0 {
		n.v.clearCause()
		n.settle()
	}
}

// WindowActive reports whether the X11 window parent (a host's top-level)
// is active: the X focus is in it (it or a window inside it has it), or,
// with no window manager, nobody has the keyboard to itself (PointerRoot,
// None, the root: a host window is active then, and a view takes the focus
// from nobody). With a window manager, XWayland's included, those mean
// another window has the keyboard (a Wayland window, an empty workspace):
// not active. The one rule for "the window is active" on Linux: the view's
// takes follow it, and a host (embed/fyne's pane) asks it here rather than
// reading the X focus itself. Asked of the server on a connection of its
// own, now. Any goroutine.
func WindowActive(parent uintptr) bool {
	return parent != 0 && initX() && C.dtx_window_active(C.Window(parent)) != 0
}

// hearsPresses: the host connection reads the person's presses (XInput
// 2.2), so OnHostPress is told. After the first NewView.
func hearsPresses() bool { return lx.ok && C.dtx_hears_presses() != 0 }

// hostPress: the person pressed in parent outside its views (hostLoop's
// goroutine): every view of it tells its host (OnHostPress, through
// postMain, in order with the focus reports).
func hostPress(parent uintptr) {
	for _, v := range viewsOf(parent) {
		v.hostPressed()
	}
}

// hostEvent: postMain's goroutine.
func hostEvent(t int, parent uintptr) {
	// Every view of the parent, taken in yet or still being made: a parent
	// destroyed before Gio's window is taken ends its views too.
	vs := viewsOf(parent)
	if t == xDestroyNotify {
		lx.mu.Lock()
		delete(lx.watched, parent)
		lx.mu.Unlock()
		delete(firstOf, parent)
		delete(activeSeen, parent)
	}
	for _, v := range vs {
		switch t {
		case xMapNotify:
			v.inSight()
		case xDestroyNotify:
			v.parentGone()
		}
	}
}

// ---------------------------------------------------------------- the view's "main thread"

var mainQ struct {
	sync.Mutex
	cond    *sync.Cond
	q       []func()
	started bool
}

// postMain runs f on the package's goroutine, after everything posted
// before it. It never blocks.
func postMain(f func()) {
	mainQ.Lock()
	if !mainQ.started {
		mainQ.started = true
		mainQ.cond = sync.NewCond(&mainQ.Mutex)
		safego.Go("giosurface: the main queue", mainQueuePanicked, runMain)
	}
	mainQ.q = append(mainQ.q, f)
	mainQ.cond.Signal()
	mainQ.Unlock()
}

func runMain() {
	for {
		mainQ.Lock()
		for len(mainQ.q) == 0 {
			mainQ.cond.Wait()
		}
		f := mainQ.q[0]
		mainQ.q[0] = nil
		mainQ.q = mainQ.q[1:]
		mainQ.Unlock()
		safego.Run("giosurface: a call on the main queue", mainQueuePanicked, f) // reported; the queue goes on
	}
}

// ---------------------------------------------------------------- Gio's end

func init() { gioEnded = x11Ended }

// x11Ended: after an invalid view event, the DestroyEvent Gio v0.10.3's X11
// driver has already queued, if it has let go of the window. Its error (a
// GPU failure, kept in Window.gpuErr and put into the event) is why the
// window ended; reading it with Window.Event would first make a new window
// (the driver is gone, so Event starts over). Read from Gio's own state:
// Window.driver nil and Window.coalesced.destroy set, both written on the
// goroutine that calls Event, which is the caller's (gio_internals.go,
// pinned by a test of the default suite). false when Gio's fields are not
// what this was written for: the loop then ends with ErrGioInternals, and
// NewView refuses such a Gio at once.
func x11Ended(w *app.Window, e app.ViewEvent) (app.DestroyEvent, bool) {
	if _, ok := e.(app.X11ViewEvent); !ok || e.Valid() {
		return app.DestroyEvent{}, false
	}
	d, err := gioQueuedDestroy(w)
	if err != nil || d == nil {
		return app.DestroyEvent{}, false
	}
	return *d, true
}

// OnMainThread reports whether the caller is on the platform's main thread.
// Always false on Linux (the toolkit's main thread is not detected here).
func OnMainThread() bool { return false }

// framePx is a frame's length as the view's device pixels: on X11 the
// host's points are the window's pixels already (SetScale is the editor's
// scale inside them).
func framePx(n, _ float32) int { return int(n + 0.5) }
