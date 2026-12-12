package embed

// Review of R100 (2026-11-26, fa68ece8), with the manager's refinements:
// (a) a panic in the host's own OnEvent or OnCloseOutcome is reported once
// and the editor KEEPS RUNNING; (b) a panic in the editor's code inside any
// exported Editor method never reaches the caller: it is recovered,
// reported once, the editor stops, the call returns.
//
// Each test runs as a host runs the editor (hcLax: strict off). A scenario
// that would end the host's process runs in a child process (zzR100Child),
// so that the test fails, saying so, instead of killing the binary.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// ---------------------------------------------------------------- helpers

const zzR100ChildEnv = "ZZ_REV_R100_CHILD"

// zzR100Child runs scenario in a child process (this test binary, only
// this test) and fails if the child died: a panic there is the host's
// process ending.
func zzR100Child(t *testing.T, scenario func(t *testing.T)) {
	t.Helper()
	if os.Getenv(zzR100ChildEnv) == t.Name() {
		hcLax(t)
		scenario(t)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+strings.ReplaceAll(t.Name(), "/", "$/^")+"$", "-test.count=1", "-test.short")
	cmd.Env = append(os.Environ(), zzR100ChildEnv+"="+t.Name())
	out, err := cmd.CombinedOutput()
	if err == nil {
		return
	}
	tail := string(out)
	if i := strings.Index(tail, "panic: "); i >= 0 && strings.Contains(tail[i:], "goroutine ") {
		tail = tail[i:]
		if len(tail) > 1500 {
			tail = tail[:1500]
		}
		t.Fatalf("the host's process ended (%v):\n%s", err, tail)
	}
	var lines []string
	for _, l := range strings.Split(tail, "\n") {
		if strings.Contains(l, "zz_rev_r100") {
			lines = append(lines, strings.TrimSpace(l))
		}
	}
	t.Fatalf("the process went on, but (%v):\n%s", err, strings.Join(lines, "\n"))
}

// zzR100Recover calls fn and returns what panicked out of it, if anything.
func zzR100Recover(fn func()) (r any) {
	defer func() { r = recover() }()
	fn()
	return nil
}

// zzR100Log captures the standard logger (display.Logf's) for the test.
type zzR100Log struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *zzR100Log) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *zzR100Log) count(s string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Count(l.buf.String(), s)
}

func zzR100CaptureLog(t *testing.T) *zzR100Log {
	l := &zzR100Log{}
	was := log.Writer()
	log.SetOutput(l)
	t.Cleanup(func() { log.SetOutput(was) })
	return l
}

// ---------------------------------------------------------------- (a) host callbacks

// (a) The host's OnEvent panics on its first call. The editor reports it and
// keeps running: Err stays nil, a later Open works, and the host still gets
// its events (OnEvent is called again).
func TestZZRevR100OnEventPanicKeepsEditorRunning(t *testing.T) {
	hcLax(t)
	var calls atomic.Int32
	var opened atomic.Int32
	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: "/ws", Store: newMemStore(map[string]string{"/ws/a.go": sample, "/ws/b.go": sample}),
		OnEvent: func(ev Event) {
			if calls.Add(1) == 1 {
				panic("host OnEvent bug")
			}
			if ev.Kind == EvOpened {
				opened.Add(1)
			}
		}}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { ed.CloseDiscard(); <-ed.Done() }()
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("a.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first (panicking) OnEvent", func() bool { return calls.Load() >= 1 })
	time.Sleep(100 * time.Millisecond)
	if err := ed.Err(); err != nil {
		t.Fatalf("a panic in the host's OnEvent stopped the editor (ruling (a): it keeps running): %v", err)
	}
	if err := ed.Open("b.go", Lines{From: 2, To: 2}); err != nil {
		t.Fatalf("Open after the host's OnEvent panicked: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for opened.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if opened.Load() == 0 {
		t.Fatalf("no EvOpened reached the host after its OnEvent panicked once (%d calls in all)", calls.Load())
	}
}

// (a) The host's OnCloseOutcome panics when told the person cancelled the
// close modal. The editor stays open and working: Err nil, typing still
// edits, SaveAll saves.
func TestZZRevR100OnCloseOutcomePanicKeepsEditorRunning(t *testing.T) {
	hcLax(t)
	told := make(chan CloseOutcome, 4)
	st := newMemStore(map[string]string{"/ws/a.go": sample})
	r := newRig(t, Options{Root: "/ws", Store: st, OnCloseOutcome: func(o CloseOutcome) {
		told <- o
		panic("host OnCloseOutcome bug")
	}})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.typeText("x")
	r.state("dirty", func(s State) bool { return s.Dirty })
	r.ed.RequestClose()
	var o CloseOutcome
	for deadline := time.Now().Add(10 * time.Second); ; { // the modal opens at a frame: answer until it has
		r.sf.on(func(port.Client, port.Host) {
			if ws := r.ed.cl.ws.Load(); ws != nil {
				ws.TestAnswerCloseModal(ui.ChooseCancel)
			}
		})
		select {
		case o = <-told:
		case <-time.After(20 * time.Millisecond):
			if time.Now().After(deadline) {
				t.Fatal("no close outcome")
			}
			continue
		}
		break
	}
	if o.Kind != CloseCancelled {
		t.Fatalf("outcome %+v, want CloseCancelled", o)
	}
	time.Sleep(100 * time.Millisecond)
	if err := r.ed.Err(); err != nil {
		t.Fatalf("a panic in the host's OnCloseOutcome stopped the editor (ruling (a): it keeps running): %v", err)
	}
	if err := r.ed.Open("a.go", Lines{From: 3, To: 3}); err != nil {
		t.Fatalf("Open after the host's OnCloseOutcome panicked: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if res, err := r.ed.SaveAll(ctx); err != nil || len(res) != 1 || res[0].Outcome != FileSaved {
		t.Fatalf("SaveAll after the host's OnCloseOutcome panicked: %+v, %v", res, err)
	}
}

// ---------------------------------------------------------------- the editor's own panics

// panicCanvas is the view's canvas with a bug (giosurface's code, the
// editor's own): every Fill panics.
type panicCanvas struct{ testCanvas }

func (*panicCanvas) Fill(port.Rect, port.Color) { panic("canvas bug") }

// A panic in the editor's own code inside the workspace's frame (the
// view's canvas; any bug in ui's drawing is the same path) is reported once
// through the host's error path (EvStopped, Err) and the editor stops.
// Today ui's own guard (Strict off) swallows it: the host is never told,
// the editor goes on as if nothing happened, and every frame logs it again.
func TestZZRevR100FramePanicIsReportedToHostOnce(t *testing.T) {
	hcLax(t)
	logs := zzR100CaptureLog(t)
	r := newRig(t, Options{Root: "/ws", Store: newMemStore(map[string]string{"/ws/a.go": sample})})
	r.open("a.go", Lines{From: 1, To: 1})
	for range 20 {
		r.sf.on(func(c port.Client, h port.Host) {
			c.Frame(h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 900, Y: 700}, Scale: 2}, &panicCanvas{}, testShaper{W: 8})
		})
	}
	time.Sleep(100 * time.Millisecond)
	n := logs.count("canvas bug")
	if err := r.ed.Err(); !errors.Is(err, ErrStopped) {
		t.Errorf("a panic in the editor's frame: Err = %v, want ErrStopped (the host was never told; logged %d times)", err, n)
	}
	if got := len(r.h.seen(EvStopped)); got != 1 {
		t.Errorf("EvStopped told %d times, want 1", got)
	}
	if n > 1 {
		t.Errorf("one bug reported %d times in 20 frames, want once", n)
	}
}

// panicSurface is the native view (giosurface.View: the editor's own code)
// with a bug in every method the host's calls reach.
// It panics only once armed.
type panicSurface struct {
	done  chan struct{}
	armed *atomic.Bool
}

func (p panicSurface) bug(what string) {
	if p.armed.Load() {
		panic("view " + what + " bug")
	}
}
func (p panicSurface) SetFrame(x, y, w, h float32) { p.bug("SetFrame") }
func (p panicSurface) SetHidden(bool)              { p.bug("SetHidden") }
func (p panicSurface) SetScale(float32)            { p.bug("SetScale") }
func (p panicSurface) Focus()                      { p.bug("Focus") }
func (p panicSurface) Restore()                    { p.bug("Restore") }
func (p panicSurface) Blur()                       { p.bug("Blur") }
func (p panicSurface) Focused() bool               { p.bug("Focused"); return false }
func (p panicSurface) Close()                      {}
func (p panicSurface) Done() <-chan struct{}       { return p.done }
func (panicSurface) Err() error                    { return nil }

// (b) Every exported Editor method that calls into the view, called on the
// host's thread: a panic in the view's code never reaches the host's
// caller; the editor stops (Err wraps ErrStopped) and the call returns.
func TestZZRevR100ViewPanicInExportedMethodsStaysInEditor(t *testing.T) {
	hcLax(t)
	calls := []struct {
		name string
		fn   func(e *Editor)
	}{
		{"Attach", func(e *Editor) { _ = e.Attach(1) }},
		{"SetFrame", func(e *Editor) { e.SetFrame(1, 2, 3, 4) }},
		{"SetScale", func(e *Editor) { e.SetScale(2) }},
		{"SetHidden", func(e *Editor) { e.SetHidden(true) }},
		{"Focus", func(e *Editor) { e.Focus() }},
		{"Restore", func(e *Editor) { e.Restore() }},
		{"Blur", func(e *Editor) { e.Blur() }},
		{"Focused", func(e *Editor) { _ = e.Focused() }},
	}
	for _, c := range calls {
		t.Run(c.name, func(t *testing.T) {
			ps := panicSurface{done: make(chan struct{}), armed: new(atomic.Bool)}
			defer close(ps.done)
			ed, err := newEditor(Options{Root: "/ws", Store: newMemStore(map[string]string{"/ws/a.go": sample})},
				func(port.Client, surfaceOptions) (surface, error) { return ps, nil })
			if err != nil {
				t.Fatal(err)
			}
			defer func() { ed.CloseDiscard() }()
			if c.name != "Attach" {
				if err := ed.Attach(1); err != nil {
					t.Fatal(err)
				}
			}
			ps.armed.Store(true)
			r := zzR100Recover(func() { c.fn(ed) })
			if r != nil {
				t.Errorf("%s: the view's panic reached the host's caller: %v", c.name, r)
			}
			if err := ed.Err(); !errors.Is(err, ErrStopped) {
				t.Errorf("%s: the editor did not stop on the view's panic: Err = %v", c.name, err)
			}
		})
	}
}

// (b) Attach makes the view on the host's thread: a panic making it (the
// native view's code) never reaches the host; Attach returns an error and
// e.mu is not left held (a later call returns).
func TestZZRevR100AttachMakerPanicStaysInEditor(t *testing.T) {
	hcLax(t)
	ed, err := newEditor(Options{Root: "/ws", Store: newMemStore(map[string]string{"/ws/a.go": sample})},
		func(port.Client, surfaceOptions) (surface, error) { panic("NewView bug") })
	if err != nil {
		t.Fatal(err)
	}
	var aerr error
	if r := zzR100Recover(func() { aerr = ed.Attach(1) }); r != nil {
		t.Errorf("a panic making the view reached Attach's caller: %v", r)
	} else if aerr == nil {
		t.Errorf("Attach returned nil after the view's maker panicked")
	}
	done := make(chan struct{})
	go func() { ed.SetFrame(0, 0, 10, 10); _ = ed.Unsaved(); ed.CloseDiscard(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("calls after the panic hang")
	}
	select {
	case <-ed.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done never closed")
	}
}

// ---------------------------------------------------------------- Serve: the host's transport

// zzStream is a host's stream (what its Listener accepts). Write may
// panic (a bug in the host's transport); Read waits until Close.
type zzStream struct {
	panicWrite, panicClose bool
	closed                 chan struct{}
	once                   sync.Once
}

func (s *zzStream) Read(p []byte) (int, error) { <-s.closed; return 0, io.EOF }
func (s *zzStream) Write(p []byte) (int, error) {
	if s.panicWrite {
		panic("host stream Write bug")
	}
	return len(p), nil
}
func (s *zzStream) Close() error {
	s.once.Do(func() { close(s.closed) })
	if s.panicClose {
		panic("host stream Close bug")
	}
	return nil
}

// zzListener is the host's wire.Listener: it hands out one stream, then
// waits until closed. Close may panic (a bug in the host's transport).
type zzListener struct {
	s          *zzStream
	gave       atomic.Bool
	panicClose bool
	closed     chan struct{}
	once       sync.Once
	accepted   chan struct{}
}

func (l *zzListener) Accept() (io.ReadWriteCloser, error) {
	if l.s != nil && l.gave.CompareAndSwap(false, true) {
		close(l.accepted)
		return l.s, nil
	}
	<-l.closed
	return nil, errors.New("closed")
}

func (l *zzListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	if l.panicClose {
		panic("host Listener.Close bug")
	}
	return nil
}

func (l *zzListener) Addr() string { return "inproc:zz-r100" }

var _ wire.Listener = (*zzListener)(nil)

// zzServe makes an editor serving l, opens a file (Serve starts accepting
// then), waits for the stream to be taken, and closes the editor.
func zzServe(t *testing.T, l *zzListener) {
	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: localRoot(t)}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.Serve(context.Background(), l, ServeOptions{Lookups: LookupOff}); err != nil {
		t.Fatal(err)
	}
	_ = ed.Attach(1)
	if err := ed.Open("a.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	if l.s != nil {
		select {
		case <-l.accepted:
		case <-time.After(10 * time.Second):
			t.Fatal("the stream was never accepted")
		}
	} else {
		time.Sleep(300 * time.Millisecond) // ServeListener is running
	}
	time.Sleep(200 * time.Millisecond) // the handshake runs
	ed.CloseDiscard()
	select {
	case <-ed.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("Done never closed")
	}
	time.Sleep(300 * time.Millisecond) // goroutines started for the close have run
}

// The host's stream (Serve's transport, accepted from the host's Listener)
// panics in Write: wire's handshake writes it on a bare goroutine
// (wire/conn.go), so the host's process ends.
func TestZZRevR100ServeHostStreamWritePanic(t *testing.T) {
	zzR100Child(t, func(t *testing.T) {
		zzServe(t, &zzListener{s: &zzStream{panicWrite: true, closed: make(chan struct{})}, closed: make(chan struct{}), accepted: make(chan struct{})})
	})
}

// The host's Listener panics in Close when the editor's Close ends the
// serving: wire.ServeListener closes it from context.AfterFunc's goroutine,
// unguarded, so the host's process ends.
func TestZZRevR100ServeHostListenerClosePanic(t *testing.T) {
	zzR100Child(t, func(t *testing.T) {
		zzServe(t, &zzListener{panicClose: true, closed: make(chan struct{}), accepted: make(chan struct{})})
	})
}

// The host's stream panics in Close when the editor's Close ends the
// serving (wire.Serve closes the link from context.AfterFunc's goroutine).
func TestZZRevR100ServeHostStreamClosePanic(t *testing.T) {
	zzR100Child(t, func(t *testing.T) {
		zzServe(t, &zzListener{s: &zzStream{panicClose: true, closed: make(chan struct{})}, closed: make(chan struct{}), accepted: make(chan struct{})})
	})
}

// ---------------------------------------------------------------- typed nils

// A Store that is a nil pointer in the interface (a host's
// `var s *MyStore; Options{Store: s}`) is the nil it means: New refuses it
// (as fyneembed.New refuses a nil *Window in its interface) or takes it as
// no Store (the files on this machine's disk). Today it is taken as a
// Store whose every call panics, each one reported as a bug in the host's
// code, and no file opens.
func TestZZRevR100TypedNilStoreIsNil(t *testing.T) {
	hcLax(t)
	for _, st := range []filestore.Store{(*memStore)(nil), (*filestore.Local)(nil)} {
		t.Run(fmt.Sprintf("%T", st), func(t *testing.T) {
			h := &host{t: t}
			m := &fakeMaker{}
			var ed *Editor
			var err error
			if r := zzR100Recover(func() { ed, err = newEditor(Options{Root: localRoot(t), Store: st, OnEvent: h.onEvent}, m.make) }); r != nil {
				t.Fatalf("New panicked: %v", r)
			}
			if err != nil {
				return // refused: fine
			}
			defer func() { ed.CloseDiscard(); <-ed.Done() }()
			_ = ed.Attach(1)
			if err := ed.Open("a.go", Lines{From: 1, To: 1}); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "the Open's outcome", func() bool { return len(h.seen(EvOpened))+len(h.seen(EvOpenFailed)) > 0 })
			if f := h.seen(EvOpenFailed); len(f) > 0 {
				t.Fatalf("New took a nil %T as a Store: the Open failed: %v", st, f[0].Err)
			}
		})
	}
}

// ---------------------------------------------------------------- report once

// Report once: the editor stopped (a job's bug), and the view's canvas has
// a bug too, so drawing the stopped line panics on every frame. That is
// one more panic, reported at most once, not once per frame: stop logs
// each one before it looks whether the editor stopped already.
func TestZZRevR100StoppedViewPanicReportedOnce(t *testing.T) {
	hcLax(t)
	logs := zzR100CaptureLog(t)
	r := newRig(t, Options{Root: "/ws", Store: newMemStore(map[string]string{"/ws/a.go": sample})})
	r.open("a.go", Lines{From: 1, To: 1})
	r.ed.cl.do(func(port.Host, *ui.Workspace) { panic("job bug") })
	waitFor(t, "the stop", func() bool { return r.ed.fault.Load() != nil })
	for range 30 {
		r.sf.on(func(c port.Client, h port.Host) {
			c.Frame(h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 900, Y: 700}, Scale: 2}, &panicCanvas{}, testShaper{W: 8})
		})
	}
	if n := logs.count("canvas bug"); n > 1 {
		t.Errorf("the stopped view's one bug was reported %d times in 30 frames, want at most once", n)
	}
	// (edited, flake pair) EvStopped is told on the events goroutine: wait
	// for it, then for every event queued until now (the queue is FIFO), so
	// that a second one would be counted too
	waitFor(t, "EvStopped", func() bool { return len(r.h.seen(EvStopped)) > 0 })
	drained := make(chan struct{})
	r.ed.ev.post(func() { close(drained) })
	waitFor(t, "the events queued before", func() bool {
		select {
		case <-drained:
			return true
		default:
			return false
		}
	})
	if n := len(r.h.seen(EvStopped)); n != 1 {
		t.Errorf("EvStopped told %d times", n)
	}
}

// (a), report once: the host's OnEvent panics on every call. The editor
// keeps running, and the host's bug is reported once, not once per event
// (here 20 keystrokes, each an event or more).
func TestZZRevR100OnEventPanicEveryTimeReportedOnce(t *testing.T) {
	hcLax(t)
	logs := zzR100CaptureLog(t)
	var calls atomic.Int32
	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: "/ws", Store: newMemStore(map[string]string{"/ws/a.go": sample}),
		OnEvent: func(ev Event) { calls.Add(1); panic("host OnEvent bug every time") }}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { ed.CloseDiscard(); <-ed.Done() }()
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("a.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "an OnEvent", func() bool { return calls.Load() >= 1 })
	time.Sleep(100 * time.Millisecond) // the file is shown
	sf := m.last()
	for range 20 {
		sf.typeText("x")
	}
	time.Sleep(200 * time.Millisecond)
	if err := ed.Err(); err != nil {
		t.Errorf("the host's OnEvent panics stopped the editor: %v", err)
	}
	if c := calls.Load(); c < 3 {
		t.Errorf("OnEvent called %d times: the host stopped getting events after its first panic", c)
	}
	if n := logs.count("host OnEvent bug every time"); n > 1 {
		t.Errorf("the host's OnEvent bug reported %d times (%d calls), want once", n, calls.Load())
	}
}
