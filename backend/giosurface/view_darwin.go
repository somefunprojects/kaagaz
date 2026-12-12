//go:build darwin && !ios

package giosurface

/*
#cgo CFLAGS: -x objective-c -fobjc-arc -Wno-deprecated-declarations
#cgo LDFLAGS: -framework AppKit -framework QuartzCore -framework CoreVideo
#include "view_darwin.h"
*/
import "C"

import (
	"math"
	"runtime/cgo"
	"sync"

	"gioui.org/app"
	"gioui.org/unit"

	"github.com/somefunprojects/kaagaz/backend/giosurface/keyhook"
	"github.com/somefunprojects/kaagaz/internal/resizetrace"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
)

// views holds every view that is not finished, by id and, once its native
// view exists, by that view's address (which is how a key press names the
// view it is aimed at).
var views struct {
	sync.Mutex
	byID  map[uint64]*View
	byPtr map[uintptr]*View
	hook  sync.Once
	keys  sync.Once
}

// viewPanic is the report of a panic in a platform callback for view id:
// that view's owner's, or the process's once the view is gone.
func viewPanic(id uint64) func(what string, r any, stack []byte) {
	return viewByID(id).panicked
}

func viewByID(id uint64) *View {
	views.Lock()
	defer views.Unlock()
	return views.byID[id]
}

// OnMainThread reports whether the caller is on the macOS main thread
// ([NSThread isMainThread]).
func OnMainThread() bool { return C.dtv_is_main() != 0 }

// NewView starts an editor surface as a native view inside the window
// opt.Parent and returns at once; the view appears there shortly after,
// hidden until SetFrame places it. See README.md for the host's side.
func NewView(client port.Client, opt ViewOptions) *View {
	v := newView(opt)
	v.native = darwinView{v}
	v.post = postMain
	v.onMain = func() bool { return C.dtv_is_main() != 0 }
	if opt.Parent == 0 {
		v.finish(ErrNoParent)
		return v
	}
	views.Lock()
	if views.byID == nil {
		views.byID, views.byPtr = map[uint64]*View{}, map[uintptr]*View{}
	}
	views.byID[v.id] = v
	views.Unlock()
	keyhook.Revive() // a hook a panic stopped starts fresh with a new view (R100)
	views.hook.Do(func() {
		C.dtv_install()
		hookKeys()
	})
	// Without the stand-in Gio would act on the host's window (close it on
	// a render error, restyle it): better no view.
	if C.dtv_facade_installed() == 0 {
		views.Lock()
		delete(views.byID, v.id)
		views.Unlock()
		v.finish(ErrGioInternals)
		return v
	}
	// The parent is looked up by address among the application's windows.
	// On the main thread that happens now, while the caller's window is
	// surely alive; from elsewhere, in the main thread's next turn.
	registered := make(chan bool, 1)
	register := func() { registered <- C.dtv_register(C.uint64_t(v.id), C.uintptr_t(opt.Parent)) != 0 }
	if v.onMain() {
		register()
	} else {
		postMain(register)
	}
	safego.Go("giosurface: the view's goroutine", v.panicked, func() { v.run(client, registered) })
	return v
}

// run is the view's goroutine: it creates the Gio window whose view is
// taken, and drives the client until Gio destroys that view. It never waits
// for the main thread while the main thread could be waiting for it.
func (v *View) run(client port.Client, registered <-chan bool) {
	var err error
	defer func() {
		views.Lock()
		delete(views.byID, v.id)
		for p, o := range views.byPtr {
			if o == v {
				delete(views.byPtr, p)
			}
		}
		views.Unlock()
		id := C.uint64_t(v.id)
		postMain(func() { C.dtv_detach(id) }) // drops the record if it is still there
		v.finish(err)
	}()
	defer safego.Catch("giosurface: the view", func(what string, r any, stack []byte) {
		err = panicErr(what, r, stack)
		v.panicked(what, r, stack) // the owner is told (embed stops the editor)
	})
	if !<-registered {
		err = ErrNoParent
		return
	}
	if v.isClosed() {
		return
	}
	// Gio v0.10.3 panics on the main thread, inside the host's loop, when
	// it cannot make a display link (display asleep, screen locked).
	if C.dtv_display_ok() == 0 {
		err = ErrNoDisplay
		return
	}
	gate := acquireWindowGateOr(v.closing)
	if gate == nil {
		return // closed while another window was being created
	}
	v.gate.Store(gate)
	defer func() {
		C.dtv_unexpect(C.uint64_t(v.id))
		gate.release()
	}()
	if v.isClosed() {
		return
	}
	C.dtv_expect(C.uint64_t(v.id))

	w := new(app.Window)
	// The size of the window Gio makes and never shows. An Option or Perform
	// after this would do nothing: once the view is in the host's window Gio
	// is given a stand-in for it (view_darwin.m, DTVWindowFacade).
	w.Option(app.Size(unit.Dp(200), unit.Dp(200)))
	s := &surface{w: w, client: client, renderer: newRenderer(v.opt.SystemFonts), gate: gate, report: v.panicked}
	s.hostKey = v.hostKey.Load
	s.platBlurred = true // not first responder until AppKit says so
	s.onFocus = v.focusMoved
	id := v.id
	// Every Invalidate of w from our goroutines goes through the gate, which
	// the main thread closes before it lets Gio destroy the view
	// (wakegate.go, dtvLetGo).
	wakes := newWakeGate()
	s.inval = wakes
	wakeGates.Store(id, wakes)
	defer func() {
		wakes.close()
		wakeGates.Delete(id)
	}()
	wake := s.invalidate
	v.wake.Store(&wake)
	v.surf.Store(s)
	err = s.run()
}

// darwinView is the native view of v. Main thread.
type darwinView struct{ v *View }

func (d darwinView) setFrame(r viewRect) {
	C.dtv_set_frame(C.uint64_t(d.v.id), C.double(r.x), C.double(r.y), C.double(r.w), C.double(r.h))
	resizetrace.Mark("native_setframe", float64(r.x), float64(r.y), float64(r.w), float64(r.h))
}
func (d darwinView) setHidden(h bool) {
	var c C.int
	if h {
		c = 1
		d.v.clearCause()
	}
	C.dtv_set_hidden(C.uint64_t(d.v.id), c)
}

// focus: the host's Focus. Its cause (OnFocus) is noted only when the
// keyboard moves now: the window is key and the view is not its first
// responder (dtv_moves_keyboard, read from AppKit, not from hostKey: a host
// that calls Focus from its own NSWindowDidBecomeKey observer, GLFW's
// delegate, may run before or after dtvObserver). In a window that is not
// key the view becomes first responder and gets the keyboard when the
// window becomes key; a view that is first responder already gets it from
// the window becoming key: either report is a FocusReactivate. Restore's
// (restore) is a FocusReactivate too: the toolkit giving its focus back as
// the window becomes key is the activation's act.
func (d darwinView) focus(restore bool) {
	cause := FocusHost
	switch {
	case restore:
		cause = FocusReactivate
	case C.dtv_in_key_event() != 0:
		cause = FocusKeyboard
	}
	noted, prev := false, FocusLost
	if C.dtv_moves_keyboard(C.uint64_t(d.v.id)) != 0 {
		noted, prev = true, d.v.noteCause(cause)
	}
	if C.dtv_focus(C.uint64_t(d.v.id)) == 0 {
		if noted {
			d.v.undoNote(prev)
		}
		d.v.focusRefused()
	}
}
func (d darwinView) blur() {
	d.v.clearCause()
	C.dtv_blur(C.uint64_t(d.v.id))
}

// owns: the window is key and the view its first responder, as AppKit has it.
func (d darwinView) owns() bool { return C.dtv_owns(C.uint64_t(d.v.id)) != 0 }

// onScreen: AppKit may display the view (dtv_on_screen).
func (d darwinView) onScreen() bool { return C.dtv_on_screen(C.uint64_t(d.v.id)) != 0 }

func (d darwinView) detach() {
	views.Lock()
	for p, o := range views.byPtr {
		if o == d.v {
			delete(views.byPtr, p)
		}
	}
	views.Unlock()
	C.dtv_detach(C.uint64_t(d.v.id))
}

// viewsOf: the views of parent that have not ended. Any goroutine.
func viewsOf(parent uintptr) (vs []*View) {
	views.Lock()
	defer views.Unlock()
	for _, v := range views.byID {
		if v.opt.Parent == parent {
			vs = append(vs, v)
		}
	}
	return vs
}

// postMain runs f on the main thread in a later turn of its loop.
func postMain(f func()) { C.dtv_post(C.uintptr_t(cgo.NewHandle(f))) }

//export dtvGoRun
func dtvGoRun(h C.uintptr_t) {
	defer safego.Catch("giosurface: dtvGoRun (a callback from the main thread)", safego.Unowned) // R100: never into the host's run loop
	hd := cgo.Handle(h)
	f := hd.Value().(func())
	hd.Delete()
	f()
}

// dtvGoCaptured: the native side has taken the Gio view made for view id.
// Returns 1 if it should go into the parent window.
//
//export dtvGoCaptured
func dtvGoCaptured(id C.uint64_t, ptr C.uintptr_t) C.int {
	defer safego.Catch("giosurface: dtvGoCaptured (a callback from the main thread)", viewPanic(uint64(id))) // R100: never into the host's run loop
	v := viewByID(uint64(id))
	if v == nil || !v.captured() {
		return 0
	}
	views.Lock()
	views.byPtr[uintptr(ptr)] = v
	views.Unlock()
	return 1
}

// dtvGoAttached: the view is in the parent window (hidden). Place it.
//
//export dtvGoAttached
func dtvGoAttached(id C.uint64_t, key C.int) {
	defer safego.Catch("giosurface: dtvGoAttached (a callback from the main thread)", viewPanic(uint64(id))) // R100: never into the host's run loop
	if v := viewByID(uint64(id)); v != nil {
		v.hostKey.Store(key != 0)
		v.nativeScale.Store(math.Float32bits(float32(C.dtv_backing_scale(id)))) // Snapshot before any frame
		v.apply()
	}
}

// dtvGoGioClose: Gio asked "its" window to close (it could not render a
// frame). That window is the view's stand-in, not the host's: the view
// closes, and its loop returns Gio's error, which Err then reports.
//
//export dtvGoGioClose
func dtvGoGioClose(id C.uint64_t) {
	defer safego.Catch("giosurface: dtvGoGioClose (a callback from the main thread)", viewPanic(uint64(id))) // R100: never into the host's run loop
	if v := viewByID(uint64(id)); v != nil {
		v.Close()
	}
}

// dtvGoInSight: a view whose focus was refused because it could not be seen
// can be seen again.
//
//export dtvGoInSight
func dtvGoInSight(id C.uint64_t) {
	defer safego.Catch("giosurface: dtvGoInSight (a callback from the main thread)", viewPanic(uint64(id))) // R100: never into the host's run loop
	if v := viewByID(uint64(id)); v != nil {
		v.inSight()
	}
}

// dtvGoQuiesce: the view's GioView is about to be let go of (dtvLetGo):
// no Invalidate of its window starts after this returns, and none is under
// way. Main thread; it waits only for calls that never wait for it.
//
//export dtvGoQuiesce
func dtvGoQuiesce(id C.uint64_t) {
	defer safego.Catch("giosurface: dtvGoQuiesce (a callback from the main thread)", viewPanic(uint64(id))) // R100: never into the host's run loop
	quiesceView(uint64(id))
}

//export dtvGoParentGone
func dtvGoParentGone(id C.uint64_t) {
	defer safego.Catch("giosurface: dtvGoParentGone (a callback from the main thread)", viewPanic(uint64(id))) // R100: never into the host's run loop
	if v := viewByID(uint64(id)); v != nil {
		v.parentGone()
	}
}

// dtvGoKey: the parent window became or stopped being the key window.
//
//export dtvGoKey
func dtvGoKey(id C.uint64_t, key C.int) {
	defer safego.Catch("giosurface: dtvGoKey (a callback from the main thread)", viewPanic(uint64(id))) // R100: never into the host's run loop
	keyChanged(viewByID(uint64(id)), key != 0)
}

// keyChanged: v's parent became or stopped being the key window. A window
// that resigns takes the keyboard with it: a cause noted for a move that
// has not been reported is no longer what a later gain is for (that one is
// the window coming back: FocusReactivate, the default).
func keyChanged(v *View, key bool) {
	if v == nil {
		return
	}
	v.hostKey.Store(key)
	if !key {
		v.clearCause()
	}
	v.focusMoved()
	if wake := v.wake.Load(); wake != nil {
		safego.Go("giosurface: a wake", v.panicked, *wake) // not from here: Invalidate on the main thread runs Gio's loop inline
	}
}

// dtvGoPressed: a mouse-down is about to be dispatched to view id, which is
// not the key window's first responder: AppKit makes it first responder
// for the press (activating its window first if need be). Main thread,
// before the event reaches the view.
//
//export dtvGoPressed
func dtvGoPressed(id C.uint64_t) {
	defer safego.Catch("giosurface: dtvGoPressed (a callback from the main thread)", viewPanic(uint64(id))) // R100: never into the host's run loop
	pressed(viewByID(uint64(id)))
}

// pressed notes a press in v as the cause of the keyboard it is about to
// get (OnFocus).
func pressed(v *View) {
	if v != nil {
		v.notePress()
		v.focusMoved() // read after AppKit has dispatched the press
	}
}

// dtvGoHostPressed: a mouse-down in view id's parent window outside every
// view, before AppKit dispatches it (view_darwin.m, dtvPressed). Main
// thread.
//
//export dtvGoHostPressed
func dtvGoHostPressed(id C.uint64_t) {
	defer safego.Catch("giosurface: dtvGoHostPressed (a callback from the main thread)", viewPanic(uint64(id))) // R100: never into the host's run loop
	hostPressedID(uint64(id))
}

func hostPressedID(id uint64) {
	if v := viewByID(id); v != nil {
		v.hostPressed()
		v.clearCause() // the host's press: no take of the view's is pending
		v.focusMoved()
	}
}

// viewKeyHook is the process's key hook (keyhook, R3): a key-down aimed at
// a Gio view. Main thread. A Gio view that is not one of ours (the
// standalone window) is left alone.
func viewKeyHook(k keyhook.Key) keyhook.Decision {
	views.Lock()
	v := views.byPtr[k.Responder]
	views.Unlock()
	if v == nil {
		return keyhook.Pass
	}
	return v.keyDown(k)
}

// hookKeys installs the key hook once: key-downs for embedded views, the
// key-ups AppKit keeps from views for every Gio view (keyhook_darwin.m).
func hookKeys() { views.keys.Do(func() { keyhook.Install(viewKeyHook) }) }

// liveNativeViews counts the Gio views taken for embedding that have not
// been deallocated. Main thread. For tests.
func liveNativeViews() int { return int(C.dtv_live_views()) }

// WindowActive is the Linux host's question (view_linux.go); on macOS the
// host asks AppKit (the window's isKeyWindow). Always false here.
func WindowActive(parent uintptr) bool { return false }

// framePx is a frame's length in points as the view's device pixels.
func framePx(n, scale float32) int { return int(n*scale + 0.5) }
