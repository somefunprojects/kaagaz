package embed

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// R101 (front, 2026-11-26): the editor never calls out (the native view,
// Gio, the host's callbacks: anything that can wait on another thread)
// while it holds e.mu or any other editor lock, and nothing the view's
// goroutine runs in answer to such a call takes a lock a caller may hold.
//
// The macOS shape: the host's main thread calls Editor.Blur; Blur held e.mu
// across the view's Blur, which runs AppKit on the main thread; AppKit
// tells Gio the view resigned first responder, and Gio parks the main
// thread until the view's goroutine has handled the focus event; that
// event reaches the editor's observe, which (with a batch in the Book)
// takes e.mu. Neither moves again: the whole app is frozen.
//
// The fake surface here behaves as that native call: it hands the UI
// goroutine a focus event and waits until it has been handled. The wait
// gives up after parkWait and records the call as stuck, so a lock held
// across the call is a test failure with a report, never a hang.

const parkWait = 2 * time.Second

// parkLog records the surface calls whose wait for the UI goroutine gave
// up.
type parkLog struct {
	mu    sync.Mutex
	stuck []string
}

func (l *parkLog) add(m string) {
	l.mu.Lock()
	l.stuck = append(l.stuck, m)
	l.mu.Unlock()
}

func (l *parkLog) list() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.stuck...)
}

// flushFocus hands the UI goroutine a focus event that changes the
// client's focus (so the client observes the workspace) and waits for it
// to be handled, as Gio's FlushEvents does on the main thread: false if it
// was not handled within parkWait.
func (s *fakeSurface) flushFocus() bool {
	handled := make(chan struct{})
	fn := func() {
		defer close(handled)
		c, ok := s.c.(*client)
		if !ok {
			return
		}
		c.Event(&fakeHost{}, port.FocusEvent{Focused: !c.focused})
	}
	t := time.NewTimer(parkWait)
	defer t.Stop()
	select {
	case s.in <- fn:
	case <-s.done:
		return true // the view is gone: nothing to wait for
	case <-t.C:
		return false
	}
	select {
	case <-handled:
		return true
	case <-t.C:
		return false
	}
}

// park makes the named surface methods (all, if none named) wait for the
// UI goroutine to handle a focus event, as on macOS's main thread.
func (s *fakeSurface) park(methods ...string) *parkLog {
	log := &parkLog{}
	want := map[string]bool{}
	for _, m := range methods {
		want[m] = true
	}
	hook := func(m string) {
		if len(want) > 0 && !want[m] || goid() == s.loopG.Load() {
			return // as Gio: a call from the view's own goroutine is applied later, on the main thread
		}
		if !s.flushFocus() {
			log.add(m)
		}
	}
	s.hook.Store(&hook)
	return log
}

func (s *fakeSurface) unpark() { s.hook.Store(nil) }

// r101Book is a host's Book holding one sealed batch: with a batch the
// client's observe asks the Editor for its Book (bk, e.mu).
func r101Book(t *testing.T) *comments.Book {
	t.Helper()
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	text := "package a\n\nvar A = 1\n"
	if _, err := book.AddBase("a.go", comments.BaseSelection{Base: "r101", Label: "HEAD", Text: text, Start: 0, End: 9, Quote: "package a"}, "why", comments.Human); err != nil {
		t.Fatal(err)
	}
	if _, err := book.Seal(comments.SealOptions{IncludeOrphaned: true}); err != nil {
		t.Fatal(err)
	}
	if n := len(book.Batches()); n != 1 {
		t.Fatalf("the Book holds %d batches, want 1", n)
	}
	t.Cleanup(func() { book.Close() })
	return book
}

// r101Call is an Editor method that calls the view, and the surface
// method it reaches.
type r101Call struct {
	name, method string
	call         func(ed *Editor)
}

var r101Calls = []r101Call{
	{"Blur", "Blur", func(ed *Editor) { ed.Blur() }},
	{"Focus", "Focus", func(ed *Editor) { ed.Focus() }},
	{"Restore", "Restore", func(ed *Editor) { ed.Restore() }},
	{"SetHidden(true)", "SetHidden", func(ed *Editor) { ed.SetHidden(true) }},
	{"SetHidden(false)", "SetHidden", func(ed *Editor) { ed.SetHidden(false) }},
	{"SetFrame(empty)", "SetFrame", func(ed *Editor) { ed.SetFrame(0, 0, 0, 0) }},
	{"SetFrame", "SetFrame", func(ed *Editor) { ed.SetFrame(10, 20, 300, 200) }},
	{"SetScale", "SetScale", func(ed *Editor) { ed.SetScale(2) }},
	{"Focused", "Focused", func(ed *Editor) { _ = ed.Focused() }},
	{"Err", "Err", func(ed *Editor) { _ = ed.Err() }},
	{"Close", "Close", func(ed *Editor) { ed.CloseDiscard() }},
}

// r101Wait runs call with a deadline: a call still running after it is a
// failure with every goroutine's stack. A call that deadlocked holds the
// Editor's lock for good, and the test's cleanup (Close) would hang until
// the package's timeout: the test panics instead, with the report.
func r101Wait(t *testing.T, what string, call func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		call()
	}()
	select {
	case <-done:
	case <-time.After(8 * parkWait):
		buf := make([]byte, 1<<20)
		buf = buf[:runtime.Stack(buf, true)]
		panic(fmt.Sprintf("R101: %s did not return in %v (deadlocked); goroutines:\n%s", what, 8*parkWait, buf))
	}
}

// TestR101SurfaceCallWaitsForViewGoroutine: each Editor method that calls
// the view, made while the view's call waits for the UI goroutine to
// handle a focus event (the Book holding a batch, so the client's observe
// takes e.mu), returns, and the UI goroutine was never kept waiting.
func TestR101SurfaceCallWaitsForViewGoroutine(t *testing.T) {
	for _, c := range r101Calls {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, Options{Root: localRoot(t), Book: r101Book(t)})
			r.open("a.go", Lines{})
			r.state("the batch counted", func(s State) bool { return s.Batches == 1 })
			if c.name == "SetHidden(false)" {
				r.ed.SetHidden(true)
			}
			if c.name == "Blur" {
				r.ed.Focus()
			}
			log := r.sf.park(c.method)
			r101Wait(t, "Editor."+c.name, func() { c.call(r.ed) })
			r.sf.unpark()
			if stuck := log.list(); len(stuck) > 0 {
				t.Errorf("Editor.%s: the view's %v waited %v for the UI goroutine to handle a focus event and gave up: the call held a lock that goroutine takes (R101)", c.name, stuck, parkWait)
			}
		})
	}
}

// TestR101AttachWaitsForViewGoroutine: Attach, with a workspace already
// made (Open before Attach) and a batch in the Book, makes the view and
// applies the frame, scale, visibility and focus asked before, each a call
// that waits for the UI goroutine: it returns, and the UI goroutine was
// never kept waiting.
func TestR101AttachWaitsForViewGoroutine(t *testing.T) {
	h := &host{t: t}
	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: localRoot(t), Book: r101Book(t), OnEvent: h.onEvent, Deliver: h.deliver}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ed.CloseDiscard()
		select {
		case <-ed.Done():
		case <-time.After(20 * time.Second):
			t.Error("Close did not finish")
		}
	})
	if err := ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the workspace", func() bool { return ed.cl.ws.Load() != nil })
	ed.SetFrame(10, 20, 300, 200)
	ed.SetScale(2)
	ed.SetHidden(false)
	ed.Focus()
	log := &parkLog{}
	m.mu.Lock()
	m.onMake = func(s *fakeSurface) {
		if !s.flushFocus() {
			log.add("making the view")
		}
		hook := func(method string) {
			if goid() == s.loopG.Load() {
				return
			}
			if !s.flushFocus() {
				log.add(method)
			}
		}
		s.hook.Store(&hook)
	}
	m.mu.Unlock()
	r101Wait(t, "Editor.Attach", func() {
		if err := ed.Attach(1); err != nil {
			t.Error(err)
		}
	})
	if sf := m.last(); sf != nil {
		sf.unpark()
	}
	if stuck := log.list(); len(stuck) > 0 {
		t.Errorf("Editor.Attach: %v waited %v for the UI goroutine to handle a focus event and gave up: Attach held a lock that goroutine takes (R101)", stuck, parkWait)
	}
}

// ---------------------------------------------------------------- the checker

// lockFaults are the calls out (into the view or the host) made while the
// caller held an editor lock, as checkCallOut found them.
var lockFaults struct {
	sync.Mutex
	list []string
}

func addLockFault(f string) {
	lockFaults.Lock()
	lockFaults.list = append(lockFaults.list, f)
	lockFaults.Unlock()
}

// takeLockFaults returns the faults found so far and forgets them.
func takeLockFaults() []string {
	lockFaults.Lock()
	defer lockFaults.Unlock()
	l := lockFaults.list
	lockFaults.list = nil
	return l
}

// probeFor is how long checkCallOut waits for an editor lock to be free
// (a time.Duration; atomic: a test shortens it while callbacks run).
var probeFor atomic.Int64

func init() { probeFor.Store(int64(2 * time.Second)) }

// probedLocks are e's locks (and the process's) that checkCallOut looks
// at: those held only briefly. A call that waits for its caller keeps the
// caller's locks taken all along, so a lock that never comes free while
// the call waits is (all but surely) the caller's. Not e.create (held
// while the workspace is made: I/O), session.wmu (a write), hostPort.emit
// (the outbox's callbacks): a lock held long by another goroutine would
// read as the caller's. The source scan covers those
// (surfacelock_scan_test.go).
func probedLocks(e *Editor) []struct {
	name string
	mu   *sync.Mutex
} {
	l := []struct {
		name string
		mu   *sync.Mutex
	}{
		{"e.mu", &e.mu}, {"e.order", &e.order}, {"client.mu", &e.cl.mu}, {"client.gateMu", &e.cl.gateMu},
		{"hostPort.mu", &e.hp.mu}, {"dispatcher.mu", &e.ev.mu}, {"lookups.mu", &e.lk.mu},
		{"bookHolders", &bookHolders.Mutex}, {"holders", &holders.Mutex}, {"e.lookMu", &e.lookMu},
	}
	if e.state != nil {
		l = append(l, struct {
			name string
			mu   *sync.Mutex
		}{"session.mu", &e.state.mu})
	}
	return l
}

// checkCallOut records a fault when the caller holds one of e's locks as
// it calls out (what): into the view (the fake surface, the fake maker),
// or a host callback (the test host's OnEvent and Deliver, and the others
// newRig wraps). It runs on every such call in every test of this
// package; newRig's cleanup and the R101 tests report what it found. A
// lock that is free at once costs a TryLock.
func checkCallOut(e *Editor, what string) {
	if e == nil {
		return
	}
	var held []string
	for _, l := range probedLocks(e) {
		if !probeFree(l.mu) {
			held = append(held, l.name)
		}
	}
	if len(held) == 0 {
		return
	}
	buf := make([]byte, 1<<14)
	buf = buf[:runtime.Stack(buf, false)]
	addLockFault(fmt.Sprintf("%s holding %s:\n%s", what, strings.Join(held, ", "), buf))
}

// probeFree reports whether mu comes free within probeFor. It yields
// first and sleeps only after: a lock held for a moment by another
// goroutine must not delay the caller (a millisecond's sleep here shifted
// the timing of other tests).
func probeFree(mu *sync.Mutex) bool {
	end := time.Now().Add(time.Duration(probeFor.Load()))
	for i := 0; ; i++ {
		if mu.TryLock() {
			mu.Unlock()
			return true
		}
		if i < 1000 {
			runtime.Gosched()
			continue
		}
		if time.Now().After(end) {
			return false
		}
		time.Sleep(time.Millisecond)
	}
}

// clientEditor is the Editor behind a view's client, nil for another
// client.
func clientEditor(c port.Client) *Editor {
	if cl, ok := c.(*client); ok {
		return cl.e
	}
	return nil
}

// reportLockFaults fails t for every fault found since the last report (a
// fault found while another test ran is reported by the next to look: its
// stack names the call).
func reportLockFaults(t *testing.T) {
	t.Helper()
	if faults := takeLockFaults(); len(faults) > 0 {
		t.Errorf("%d calls out made holding an editor lock (R101):\n%s", len(faults), strings.Join(faults, "\n"))
	}
}

// checkHostCallbacks wraps the host callbacks in o that the test set
// with the lock check, for the Editor ed will hold (OnEvent and Deliver of
// the test host check themselves).
func checkHostCallbacks(o *Options, ed *atomic.Pointer[Editor]) {
	if fn := o.HostKey; fn != nil {
		o.HostKey = func(k KeyPress) bool { checkCallOut(ed.Load(), "HostKey"); return fn(k) }
	}
	if fn := o.OnFocus; fn != nil {
		o.OnFocus = func(f bool, c FocusCause) { checkCallOut(ed.Load(), "OnFocus"); fn(f, c) }
	}
	if fn := o.OnFocusOut; fn != nil {
		o.OnFocusOut = func(b bool) { checkCallOut(ed.Load(), "OnFocusOut"); fn(b) }
	}
	if fn := o.OnHostPress; fn != nil {
		o.OnHostPress = func() { checkCallOut(ed.Load(), "OnHostPress"); fn() }
	}
	if fn := o.OnCloseOutcome; fn != nil {
		o.OnCloseOutcome = func(c CloseOutcome) { checkCallOut(ed.Load(), "OnCloseOutcome"); fn(c) }
	}
	if fn := o.OpenElsewhere; fn != nil {
		o.OpenElsewhere = func(r Ref) { checkCallOut(ed.Load(), "OpenElsewhere"); fn(r) }
	}
	if fn := o.Deliver; fn != nil {
		o.Deliver = func(ctx context.Context, b Batch) (Reach, error) {
			checkCallOut(ed.Load(), "Deliver")
			return fn(ctx, b)
		}
	}
}

// goid is the calling goroutine's id, from its stack's header
// ("goroutine 123 [running]:").
func goid() int64 {
	var buf [64]byte
	b := buf[:runtime.Stack(buf[:], false)]
	b = bytes.TrimPrefix(b, []byte("goroutine "))
	if i := bytes.IndexByte(b, ' '); i > 0 {
		b = b[:i]
	}
	n, _ := strconv.ParseInt(string(b), 10, 64)
	return n
}

// TestR101NoCallOutUnderAnEditorLock calls every Editor method that
// reaches the view, Attach included, and fails for each call into the view
// made while the caller held an editor lock.
func TestR101NoCallOutUnderAnEditorLock(t *testing.T) {
	reportLockFaults(t) // any found earlier in the run
	h := &host{t: t}
	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: localRoot(t), OnEvent: h.onEvent, Deliver: h.deliver}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	h.ed.Store(ed)
	ed.SetFrame(10, 20, 300, 200)
	ed.SetScale(2)
	ed.Focus()
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	for _, c := range r101Calls {
		c.call(ed)
	}
	select {
	case <-ed.Done():
	case <-time.After(20 * time.Second):
		t.Error("Close did not finish")
	}
	reportLockFaults(t)
}

// TestR101CheckerSeesALockHeld: the checker itself finds a call made
// holding each lock it looks at, into the view and to the host.
func TestR101CheckerSeesALockHeld(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t), StateDir: t.TempDir()})
	r.open("a.go", Lines{})
	reportLockFaults(t)
	was := probeFor.Swap(int64(100 * time.Millisecond))
	defer probeFor.Store(was)
	mine := func(faults []string) (n int) {
		for _, f := range faults {
			if strings.HasPrefix(f, "surface.SetHidden ") || strings.HasPrefix(f, "probe ") {
				n++
			}
		}
		return n
	}
	for _, l := range probedLocks(r.ed) {
		l.mu.Lock()
		r.sf.SetHidden(false)
		checkCallOut(r.ed, "probe")
		l.mu.Unlock()
		if n := mine(takeLockFaults()); n != 2 {
			t.Errorf("holding %s: the checker found %d faults for a view call and a host call, want 2", l.name, n)
		}
	}
	if len(probedLocks(r.ed)) < 11 {
		t.Errorf("the checker looks at %d locks, want 11 (session.mu with a StateDir)", len(probedLocks(r.ed)))
	}
	r.sf.SetHidden(false)
	checkCallOut(r.ed, "probe")
	if n := mine(takeLockFaults()); n != 0 {
		t.Errorf("the checker found %d faults with no lock held, want 0", n)
	}
}

// r101Order records the view calls a fake receives, in order; wait, if
// set, is called inside the first Blur.
type r101Order struct {
	mu    sync.Mutex
	calls []string
}

func (o *r101Order) add(m string) {
	o.mu.Lock()
	o.calls = append(o.calls, m)
	o.mu.Unlock()
}

func (o *r101Order) list() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.calls...)
}

// TestR101CallsWhileTheViewRunsAreQueuedInOrder: while one caller is
// inside the view (Blur, waiting as on macOS's main thread), calls from
// other goroutines return without waiting for it, and the view receives
// every call in the order the Editor was asked, Close last and nothing
// after it.
func TestR101CallsWhileTheViewRunsAreQueuedInOrder(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t), Book: r101Book(t)})
	r.open("a.go", Lines{})
	order := &r101Order{}
	inside, release := make(chan struct{}), make(chan struct{})
	first := true
	hook := func(m string) {
		if goid() == r.sf.loopG.Load() {
			return
		}
		order.add(m)
		if m == "Blur" && first {
			first = false
			close(inside)
			<-release
		}
	}
	r.sf.hook.Store(&hook)
	blurred := make(chan struct{})
	go func() {
		defer close(blurred)
		r.ed.Blur()
	}()
	<-inside
	others := make(chan struct{})
	go func() {
		defer close(others)
		r.ed.Focus()
		r.ed.SetHidden(true)
		r.ed.SetFrame(1, 2, 3, 4)
		_ = r.ed.Focused() // a read: made at once, not queued
		r.ed.CloseDiscard()
		r.ed.Restore() // after Close: never reaches the view
	}()
	select {
	case <-others:
	case <-time.After(parkWait):
		close(release) // let Blur go: no hang, a report
		<-others
		t.Fatalf("calls made while Blur was inside the view waited for it (%v)", parkWait)
	}
	close(release)
	<-blurred
	select {
	case <-r.ed.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("Close did not finish")
	}
	r.sf.unpark()
	got := strings.Join(order.list(), " ")
	if want := "Blur Focused Focus SetHidden SetFrame Close"; got != want {
		t.Errorf("the view received %q, want %q (asked order, Close last)", got, want)
	}
}

// TestR101ViewCallsBackIntoTheEditor: a view call that, on the caller's
// own goroutine, calls back into the Editor (AppKit answering a native
// call with a host callback that focuses the editor) neither deadlocks nor
// reorders: the inner call is made after the outer one returns.
func TestR101ViewCallsBackIntoTheEditor(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t), Book: r101Book(t)})
	r.open("a.go", Lines{})
	order := &r101Order{}
	var once sync.Once
	hook := func(m string) {
		if goid() == r.sf.loopG.Load() {
			return
		}
		order.add(m)
		if m == "Blur" {
			once.Do(func() {
				r.ed.Focus()
				_ = r.ed.Focused()
				_ = r.ed.Err()
			})
			order.add("Blur returns")
		}
	}
	r.sf.hook.Store(&hook)
	r101Wait(t, "Editor.Blur calling back into the Editor", func() { r.ed.Blur() })
	r.sf.unpark()
	got := strings.Join(order.list(), " ")
	if want := "Blur Focused Err Blur returns Focus"; got != want {
		t.Errorf("the view received %q, want %q", got, want)
	}
}

// TestR101AttachRacingClose: a Close made while Attach is making the view
// closes that view, Attach says ErrClosed, and Close's work does not wait
// for the view (no hand-over waits on a view's teardown: finish): Done
// comes while the view is still being made; the view's calls reach the
// editor no more.
func TestR101AttachRacingClose(t *testing.T) {
	h := &host{t: t}
	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: localRoot(t), OnEvent: h.onEvent, Deliver: h.deliver}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	inMake, goOn := make(chan struct{}), make(chan struct{})
	m.mu.Lock()
	m.onMake = func(*fakeSurface) {
		close(inMake)
		<-goOn
	}
	m.mu.Unlock()
	attached := make(chan error, 1)
	go func() { attached <- ed.Attach(1) }()
	<-inMake
	r101Wait(t, "Close while Attach makes the view", func() { ed.CloseDiscard() })
	select {
	case <-ed.Done():
	case <-time.After(10 * time.Second):
		close(goOn)
		t.Fatal("Close's work waited for the view being made")
	}
	close(goOn)
	if err := <-attached; !errors.Is(err, ErrClosed) {
		t.Errorf("Attach racing Close: %v, want ErrClosed", err)
	}
	sf := m.last()
	waitFor(t, "the view made meanwhile closed", func() bool {
		sf.mu.Lock()
		defer sf.mu.Unlock()
		return sf.closes == 1
	})
	select {
	case <-sf.Done():
	case <-time.After(10 * time.Second):
		t.Error("the view made while Close ran never ended")
	}
	if !ed.cl.retired.Load() {
		t.Error("the view's calls still reach the editor after Close's work")
	}
	reportLockFaults(t)
}

// TestR101PanickingViewCloseLetsGoOfStateAndBook: the view's Close panics
// and the view never ends; Close's work still runs to its end: StateDir
// and the host's Book are let go (a New may take them), and the view's
// calls reach the workspace no more.
func TestR101PanickingViewCloseLetsGoOfStateAndBook(t *testing.T) {
	book := r101Book(t)
	h := &host{t: t}
	m := &fakeMaker{}
	dir := t.TempDir()
	ed, err := newEditor(Options{Root: localRoot(t), StateDir: dir, Book: book, CloseWait: 200 * time.Millisecond, OnEvent: h.onEvent, Deliver: h.deliver}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	h.ed.Store(ed)
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the workspace", func() bool { return ed.cl.ws.Load() != nil })
	sf := m.last()
	defer sf.once.Do(func() { close(sf.quit) })
	hook := func(method string) {
		if method == "Close" {
			panic("r101: the view's Close panics")
		}
	}
	sf.hook.Store(&hook)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the view's Close panic did not reach Close's caller")
			}
		}()
		ed.CloseDiscard()
	}()
	select {
	case <-ed.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done did not close")
	}
	waitFor(t, "StateDir let go", func() bool {
		holders.Lock()
		defer holders.Unlock()
		for _, h := range holders.m {
			if h == ed.hold {
				return false
			}
		}
		return true
	})
	waitFor(t, "the host's Book let go", func() bool {
		bookHolders.Lock()
		defer bookHolders.Unlock()
		return bookHolders.m[book] == nil
	})
	if !ed.cl.retired.Load() {
		t.Error("the view's calls still reach the workspace")
	}
	sf.hook.Store(nil)
}
