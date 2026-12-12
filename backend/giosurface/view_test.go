package giosurface

import (
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface/keyhook"
	"github.com/somefunprojects/kaagaz/port"
)

// The embedded view's pure state, with a recording platform view and a fake
// main thread: no display, no AppKit.

type fakeNative struct {
	mu    sync.Mutex
	ops   []viewOp
	owner bool // the platform's answer to owns, set by the test
}

func (f *fakeNative) add(o viewOp) { f.mu.Lock(); f.ops = append(f.ops, o); f.mu.Unlock() }

func (f *fakeNative) setFrame(r viewRect) { f.add(viewOp{kind: opSetFrame, r: r}) }
func (f *fakeNative) setHidden(h bool) {
	if h {
		f.add(viewOp{kind: opHide})
	} else {
		f.add(viewOp{kind: opShow})
	}
}
func (f *fakeNative) focus(r bool) { f.add(viewOp{kind: opFocus, restore: r}) }
func (f *fakeNative) blur()        { f.add(viewOp{kind: opBlur}) }
func (f *fakeNative) detach()      { f.add(viewOp{kind: opDetach}) }
func (f *fakeNative) owns() bool   { f.mu.Lock(); defer f.mu.Unlock(); return f.owner }
func (f *fakeNative) own(o bool)   { f.mu.Lock(); f.owner = o; f.mu.Unlock() }

// take returns the calls made since the last take.
func (f *fakeNative) take() []viewOp {
	f.mu.Lock()
	defer f.mu.Unlock()
	o := f.ops
	f.ops = nil
	return o
}

// fakeMain is the main thread's queue: posted functions wait for turn().
type fakeMain struct {
	mu     sync.Mutex
	queue  []func()
	onMain bool
}

func (m *fakeMain) post(f func()) { m.mu.Lock(); m.queue = append(m.queue, f); m.mu.Unlock() }

func (m *fakeMain) turn() int {
	m.mu.Lock()
	q := m.queue
	m.queue = nil
	m.mu.Unlock()
	for _, f := range q {
		f()
	}
	return len(q)
}

func (m *fakeMain) isMain() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.onMain }

func testView(opt ViewOptions, onMain bool) (*View, *fakeNative, *fakeMain) {
	n, m := &fakeNative{}, &fakeMain{onMain: onMain}
	v := newView(opt)
	v.native, v.post, v.onMain = n, m.post, m.isMain
	return v, n, m
}

func wantOps(t *testing.T, what string, got []viewOp, want ...viewOp) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: native calls %v, want %v", what, got, want)
	}
}

var (
	hideOp   = viewOp{kind: opHide}
	showOp   = viewOp{kind: opShow}
	focusOp  = viewOp{kind: opFocus}
	blurOp   = viewOp{kind: opBlur}
	detachOp = viewOp{kind: opDetach}
)

func frameOp(x, y, w, h float32) viewOp { return viewOp{kind: opSetFrame, r: viewRect{x, y, w, h}} }

// What the host asks before the native view exists is recorded, and applied
// in one go when it does.
func TestViewAppliesRecordedStateWhenAttached(t *testing.T) {
	v, n, _ := testView(ViewOptions{}, true)
	v.SetFrame(10, 20, 300, 400)
	v.SetFrame(10, 20, 320, 400)
	v.Focus()
	wantOps(t, "before the native view exists", n.take())
	if !v.captured() {
		t.Fatal("captured: an open view must be kept")
	}
	v.apply()
	wantOps(t, "at attach", n.take(), frameOp(10, 20, 320, 400), showOp, focusOp)
	v.apply()
	wantOps(t, "nothing changed", n.take())
	v.SetFrame(10, 20, 320, 400)
	wantOps(t, "same frame again", n.take())
	v.SetFrame(0, 0, 100, 100)
	wantOps(t, "moved", n.take(), frameOp(0, 0, 100, 100))
}

// A view with no frame stays hidden, and a Focus asked of it waits.
func TestViewHiddenUntilFirstFrame(t *testing.T) {
	v, n, _ := testView(ViewOptions{}, true)
	v.captured()
	v.apply()
	v.Focus()
	wantOps(t, "no frame yet", n.take())
	v.SetFrame(1, 2, 3, 4)
	wantOps(t, "first frame", n.take(), frameOp(1, 2, 3, 4), showOp, focusOp)
}

func TestViewHideShow(t *testing.T) {
	v, n, _ := testView(ViewOptions{}, true)
	v.captured()
	v.SetFrame(0, 0, 10, 10)
	n.take()
	v.SetHidden(true)
	wantOps(t, "hide", n.take(), hideOp)
	v.Focus()
	wantOps(t, "focus while hidden waits", n.take())
	v.SetFrame(5, 5, 10, 10)
	wantOps(t, "moved while hidden", n.take(), frameOp(5, 5, 10, 10))
	v.SetHidden(false)
	wantOps(t, "show applies the waiting focus", n.take(), showOp, focusOp)

	v.SetHidden(true)
	n.take()
	v.Focus()
	v.SetHidden(true) // hiding again drops the waiting focus
	v.SetHidden(false)
	wantOps(t, "show after focus was dropped", n.take(), showOp)

	v.Focus()
	v.Blur() // the last one wins
	wantOps(t, "focus then blur", n.take(), focusOp, blurOp)
	v.SetHidden(true)
	n.take()
	v.Focus()
	v.Blur()
	v.SetHidden(false)
	wantOps(t, "blur cancels a waiting focus", n.take(), blurOp, showOp)
}

// Off the main thread a call only posts; on it, the native call is made
// before the method returns.
func TestViewThreading(t *testing.T) {
	v, n, m := testView(ViewOptions{}, false)
	v.captured()
	v.SetFrame(0, 0, 10, 10)
	v.Focus()
	wantOps(t, "off main: nothing yet", n.take())
	if m.turn() == 0 {
		t.Fatal("off main: nothing was posted")
	}
	wantOps(t, "after the main thread's turn", n.take(), frameOp(0, 0, 10, 10), showOp, focusOp)

	// A main thread that never turns must not hold up any caller.
	done := make(chan struct{})
	go func() {
		defer close(done)
		v.SetFrame(1, 1, 1, 1)
		v.SetHidden(true)
		v.Focus()
		v.Blur()
		_ = v.Focused()
		_ = v.Err()
		v.Close()
		v.Close()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a method waited for the main thread")
	}
}

func TestViewCloseAfterAttach(t *testing.T) {
	v, n, _ := testView(ViewOptions{}, true)
	v.captured()
	v.SetFrame(0, 0, 10, 10)
	n.take()
	v.Close()
	wantOps(t, "close", n.take(), detachOp)
	v.Close()
	v.SetFrame(1, 1, 1, 1)
	v.SetHidden(true)
	v.Focus()
	v.apply()
	wantOps(t, "after close nothing reaches the native view", n.take())
	select {
	case <-v.Done():
		t.Fatal("Done closed before Gio's loop returned")
	default:
	}
	v.finish(nil) // Gio destroyed the view, the loop returned
	select {
	case <-v.Done():
	default:
		t.Fatal("Done not closed")
	}
	if v.Err() != nil {
		t.Errorf("Err after Close: %v", v.Err())
	}
	v.finish(errors.New("late")) // idempotent
	if v.Err() != nil {
		t.Errorf("second finish changed Err: %v", v.Err())
	}
}

// Close before Gio has made the view: the view is refused when it arrives
// and never enters the window.
func TestViewCloseBeforeAttach(t *testing.T) {
	v, n, _ := testView(ViewOptions{}, true)
	v.SetFrame(0, 0, 10, 10)
	v.Close()
	if v.captured() {
		t.Fatal("captured after Close: the view must be let go")
	}
	v.apply()
	wantOps(t, "never attached", n.take())
}

func TestViewParentClosesFirst(t *testing.T) {
	v, n, _ := testView(ViewOptions{}, true)
	v.captured()
	v.SetFrame(0, 0, 10, 10)
	n.take()
	v.parentGone()
	wantOps(t, "parent closed", n.take(), detachOp)
	v.parentGone()
	v.Close()
	wantOps(t, "only one detach", n.take())
	v.finish(nil)
	if !errors.Is(v.Err(), ErrParentClosed) {
		t.Errorf("Err = %v, want ErrParentClosed", v.Err())
	}

	// The parent goes before the view arrived.
	v, n, _ = testView(ViewOptions{}, true)
	v.parentGone()
	if v.captured() {
		t.Fatal("captured after the parent closed")
	}
	wantOps(t, "never attached", n.take())

	// Close first, then the parent: not an error.
	v, _, _ = testView(ViewOptions{}, true)
	v.captured()
	v.Close()
	v.parentGone()
	v.finish(nil)
	if v.Err() != nil {
		t.Errorf("Err = %v after Close then parent close", v.Err())
	}
}

// OnFocus is told the platform's answer when it changes only, on the main
// thread's next turn (never inside the call that caused it), and hears
// false when the view ends.
func TestViewFocusReports(t *testing.T) {
	var got []bool
	v, n, m := testView(ViewOptions{OnFocus: func(has bool, _ FocusCause) { got = append(got, has) }}, true)
	v.captured()
	n.own(true) // the platform gave the view the keyboard
	v.focusMoved()
	v.focusMoved()
	if len(got) != 0 {
		t.Fatalf("OnFocus called inline: %v", got)
	}
	m.turn()
	if !reflect.DeepEqual(got, []bool{true}) {
		t.Fatalf("OnFocus calls %v, want [true]", got)
	}
	if !v.Focused() {
		t.Error("Focused() false after the editor took the keyboard")
	}
	v.finish(nil)
	v.focusMoved() // a late trigger from a dying loop
	m.turn()
	if !reflect.DeepEqual(got, []bool{true, false}) {
		t.Errorf("OnFocus calls %v, want [true false]", got)
	}
	if v.Focused() {
		t.Error("Focused() true after the view ended")
	}
}

func TestViewKeyDown(t *testing.T) {
	var hostSaw []KeyPress
	var out []bool
	take := false
	v, n, _ := testView(ViewOptions{
		HostKey:    func(k KeyPress) bool { hostSaw = append(hostSaw, k); return take },
		OnFocusOut: func(backward bool) { out = append(out, backward) },
	}, true)
	v.captured()
	v.SetFrame(0, 0, 10, 10)
	n.take()

	if d := v.keyDown(KeyPress{Code: 0, Chars: "a"}); d != keyhook.Pass {
		t.Errorf("plain key, host says no: %v, want Pass", d)
	}
	take = true
	if d := v.keyDown(KeyPress{Code: 1, Mods: keyhook.Cmd, Chars: "s"}); d != keyhook.ToHost {
		t.Errorf("host takes cmd-S: %v, want ToHost", d)
	}
	if len(hostSaw) != 2 || hostSaw[1].Code != 1 || hostSaw[1].Mods != keyhook.Cmd {
		t.Errorf("HostKey saw %+v", hostSaw)
	}
	// Marked text open: the input method keeps the key, the host is not asked.
	if d := v.keyDown(KeyPress{Code: 1, Chars: "s", Composing: true}); d != keyhook.Pass || len(hostSaw) != 2 {
		t.Errorf("composing: %v, HostKey calls %d; want Pass and no call", d, len(hostSaw))
	}
	// The host is asked before ctrl-tab is read as focus-out.
	if d := v.keyDown(KeyPress{Code: keyCodeTab, Mods: keyhook.Ctrl}); d != keyhook.ToHost || len(out) != 0 {
		t.Errorf("host takes ctrl-tab: %v, OnFocusOut calls %v", d, out)
	}
	take = false
	if d := v.keyDown(KeyPress{Code: keyCodeTab}); d != keyhook.Pass || len(out) != 0 {
		t.Errorf("plain tab: %v %v; the editor keeps Tab", d, out)
	}
	if d := v.keyDown(KeyPress{Code: keyCodeTab, Mods: keyhook.Shift}); d != keyhook.Pass || len(out) != 0 {
		t.Errorf("shift-tab: %v %v; the editor keeps it", d, out)
	}
	wantOps(t, "no blur so far", n.take())
	if d := v.keyDown(KeyPress{Code: keyCodeTab, Mods: keyhook.Ctrl}); d != keyhook.Consume {
		t.Errorf("ctrl-tab: %v, want Consume", d)
	}
	wantOps(t, "ctrl-tab gives the keyboard back first", n.take(), blurOp)
	if d := v.keyDown(KeyPress{Code: keyCodeTab, Mods: keyhook.Ctrl | keyhook.Shift | keyhook.CapsLock}); d != keyhook.Consume {
		t.Errorf("ctrl-shift-tab: %v, want Consume", d)
	}
	if !reflect.DeepEqual(out, []bool{false, true}) {
		t.Errorf("OnFocusOut calls %v, want [false true]", out)
	}
	if d := v.keyDown(KeyPress{Code: keyCodeTab, Mods: keyhook.Ctrl | keyhook.Cmd}); d != keyhook.Pass {
		t.Errorf("cmd-ctrl-tab: %v, want Pass", d)
	}
	if d := v.keyDown(KeyPress{Code: keyCodeTab, Mods: keyhook.Ctrl, Composing: true}); d != keyhook.Pass {
		t.Errorf("ctrl-tab while composing: %v, want Pass", d)
	}

	// No callbacks: everything passes.
	v, _, _ = testView(ViewOptions{}, true)
	if d := v.keyDown(KeyPress{Code: keyCodeTab, Mods: keyhook.Ctrl}); d != keyhook.Pass {
		t.Errorf("ctrl-tab without OnFocusOut: %v, want Pass", d)
	}
}

// Many goroutines and the main thread use one view at once (run with -race).
func TestViewConcurrentUse(t *testing.T) {
	v, n, m := testView(ViewOptions{OnFocus: func(bool, FocusCause) {}}, false)
	stop := make(chan struct{})
	var mainDone sync.WaitGroup
	mainDone.Add(1)
	go func() { // the main thread
		defer mainDone.Done()
		v.captured()
		for {
			select {
			case <-stop:
				m.turn()
				return
			default:
				m.turn()
				v.apply()
			}
		}
	}()
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 200 {
				v.SetFrame(float32(g), float32(i), 10, 10)
				v.SetHidden(i%7 == 0)
				v.Focus()
				v.Blur()
				n.own(i%2 == 0)
				v.focusMoved()
				_ = v.Focused()
			}
		}()
	}
	wg.Wait()
	v.Close()
	close(stop)
	mainDone.Wait()
	v.apply()
	ops := n.take()
	detaches := 0
	for i, o := range ops {
		if o.kind == opDetach {
			detaches++
			if i != len(ops)-1 {
				t.Errorf("a native call followed detach: %v", ops[i+1])
			}
		}
	}
	if detaches != 1 {
		t.Errorf("%d detaches, want 1", detaches)
	}
}

func TestViewBadFrame(t *testing.T) {
	v, n, _ := testView(ViewOptions{}, true)
	v.captured()
	nan := float32(0)
	nan /= nan
	v.SetFrame(nan, 5, -3, 10)
	// Made finite and not negative; and a view of no width stays hidden.
	wantOps(t, "NaN and negative size", n.take(), frameOp(0, 5, 0, 10))
	v.SetFrame(0, 5, 20, 10)
	wantOps(t, "a size", n.take(), frameOp(0, 5, 20, 10), showOp)
}

// A view of no size is hidden like SetHidden(true): a Focus asked meanwhile
// waits for a size, and the view shows again with it.
func TestViewEmptyFrameHidesUntilSized(t *testing.T) {
	v, n, _ := testView(ViewOptions{}, true)
	v.captured()
	v.SetFrame(10, 10, 300, 300)
	n.take()
	v.SetFrame(10, 10, 300, 0)
	wantOps(t, "collapsed", n.take(), hideOp, frameOp(10, 10, 300, 0))
	v.Focus()
	wantOps(t, "focus while collapsed", n.take())
	v.SetFrame(10, 10, 300, 200)
	wantOps(t, "sized again", n.take(), frameOp(10, 10, 300, 200), showOp, focusOp)
}

// The parent closing ends a view that waits for the window gate, as Close does.
func TestViewGateWaitEndsWhenClosing(t *testing.T) {
	held := acquireWindowGate()
	defer held.release()
	v, _, _ := testView(ViewOptions{}, true)
	got := make(chan *gateHold, 1)
	go func() { got <- acquireWindowGateOr(v.closing) }()
	v.parentGone()
	select {
	case g := <-got:
		if g != nil {
			t.Error("the gate was handed out while held")
		}
	case <-time.After(2 * time.Second):
		t.Error("parentGone did not end the wait for the window gate")
	}
}

func TestWindowGate(t *testing.T) {
	a := acquireWindowGate()
	got := make(chan *gateHold)
	go func() { got <- acquireWindowGate() }()
	select {
	case <-got:
		t.Fatal("two holders at once")
	case <-time.After(20 * time.Millisecond):
	}
	a.release()
	a.release() // a second release must not free the next holder's turn
	b := <-got
	select {
	case windowGate <- struct{}{}:
		<-windowGate
		t.Fatal("the gate was free while held")
	default:
	}
	b.release()
	(*gateHold)(nil).release()
}

// focusClient records the focus events a client is given.
type focusClient struct{ got []bool }

func (c *focusClient) Event(h port.Host, e port.Event) {
	if f, ok := e.(port.FocusEvent); ok {
		c.got = append(c.got, f.Focused)
	}
}
func (c *focusClient) Frame(port.Host, port.FrameInfo, port.Canvas, port.Shaper) {}
func (c *focusClient) TextInput() port.TextInputClient                           { return nil }

// The spike's startup failure: Gio grants the key focus asked for in the
// first frame whatever the window's first responder is. The client has the
// keyboard only when Gio's focus, the first responder and (embedded) the
// host window's key state all say so.
func TestSurfaceFocusNeedsFirstResponder(t *testing.T) {
	c := &focusClient{}
	key := false
	triggers := 0 // the view's: each change of the client's word or the platform's
	s := &surface{client: c, platBlurred: true, hostKey: func() bool { return key },
		onFocus: func() { triggers++ }}
	step := func(what string, want ...bool) {
		t.Helper()
		s.tellFocus()
		if !reflect.DeepEqual(c.got, want) && (len(c.got) != 0 || len(want) != 0) {
			t.Errorf("%s: client heard %v, want %v", what, c.got, want)
		}
		if triggers < len(c.got) {
			t.Errorf("%s: view triggered %d times, client heard %v", what, triggers, c.got)
		}
	}
	s.keyFocus = true // the first frame's FocusCmd was granted
	step("Gio focus alone")
	s.setPlatformFocus(true) // the view became first responder
	step("first responder in a window that is not key")
	key = true
	step("and the window is key", true)
	step("no change", true)
	key = false
	step("window resigned key", true, false)
	key = true
	step("key again", true, false, true)
	s.setPlatformFocus(false) // click on the host
	step("first responder moved away", true, false, true, false)

	// A standalone window has no host: Gio's own word and the platform's.
	c = &focusClient{}
	s = &surface{client: c}
	s.setPlatformFocus(false) // the platform's word: not first responder
	s.keyFocus = true
	s.tellFocus()
	if len(c.got) != 0 {
		t.Errorf("standalone, not first responder: client heard %v", c.got)
	}
	s.setPlatformFocus(true)
	s.tellFocus()
	if !reflect.DeepEqual(c.got, []bool{true}) {
		t.Errorf("standalone: client heard %v, want [true]", c.got)
	}
	// A bare router (the offscreen tests): Gio's focus is all there is.
	c = &focusClient{}
	s = &surface{client: c}
	s.keyFocus = true
	s.tellFocus()
	if !reflect.DeepEqual(c.got, []bool{true}) {
		t.Errorf("no window: client heard %v, want [true]", c.got)
	}
}

func TestNewViewWithoutParent(t *testing.T) {
	v := NewView(&focusClient{}, ViewOptions{})
	select {
	case <-v.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("a view with no parent never ended")
	}
	if v.Err() == nil {
		t.Fatal("Err is nil for a view with no parent")
	}
	// Its methods are still safe.
	v.SetFrame(0, 0, 1, 1)
	v.SetHidden(false)
	v.Focus()
	v.Blur()
	v.Close()
	if v.Focused() {
		t.Error("Focused() true")
	}
}
