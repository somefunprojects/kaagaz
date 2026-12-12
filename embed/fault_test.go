package embed

// R100: a panic never ends the host's process. The editor stops (one
// EvStopped, Err wraps ErrStopped and the *PanicError), its unsaved text
// stays reachable through SaveAll, and every later call returns.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// stoppedErr checks err is the stop, with its panic and stack.
func stoppedErr(t *testing.T, err error, what string) *PanicError {
	t.Helper()
	var pe *PanicError
	if !errors.Is(err, ErrStopped) || !errors.As(err, &pe) {
		t.Fatalf("%s: %v, want ErrStopped with a *PanicError", what, err)
	}
	if len(pe.Stack) == 0 {
		t.Fatalf("%s: no stack in %v", what, pe)
	}
	return pe
}

// A job on the view's goroutine panics while input is being taken in (the
// gate entered, a key event running it): the editor stops, says so once,
// keeps the unsaved text for SaveAll, and every call returns afterwards.
func TestStopKeepsUnsavedTextAndEveryCallReturns(t *testing.T) {
	hcLax(t)
	st := newMemStore(map[string]string{"/ws/a.go": sample})
	var outcomes atomic.Value
	r := newRig(t, Options{Root: "/ws", Store: st, HostKey: func(KeyPress) bool { panic("host HostKey bug") },
		OnCloseOutcome: func(o CloseOutcome) { outcomes.Store(o) }})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.typeText("x")
	r.state("dirty", func(s State) bool { return s.Dirty })

	// Two panics on two paths: a job's, run by an event (on the UI
	// goroutine, the input gate entered), and the host's HostKey (the main
	// thread, in a real view).
	r.sf.on(func(c port.Client, h port.Host) {
		r.ed.cl.do(func(port.Host, *ui.Workspace) { panic("job bug") })
		c.Event(h, port.FocusEvent{Focused: true})
	})
	waitFor(t, "EvStopped", func() bool { return len(r.h.seen(EvStopped)) > 0 })
	if r.ed.hostKey(KeyPress{}) {
		t.Fatal("a panicking HostKey took the key")
	}
	if b := r.ed.cl.busy.Load(); b != 0 {
		t.Fatalf("the input gate still counts %d inputs under way", b)
	}
	time.Sleep(50 * time.Millisecond) // frames run: the stopped line, never a second report
	if n := len(r.h.seen(EvStopped)); n != 1 {
		t.Fatalf("EvStopped told %d times", n)
	}
	pe := stoppedErr(t, r.h.seen(EvStopped)[0].Err, "EvStopped")
	if pe.Value != "job bug" || pe.Host {
		t.Fatalf("first panic reported as %+v", pe)
	}
	stoppedErr(t, r.ed.Err(), "Err")

	// Calls that would change the editor say so; none hangs.
	stoppedErr(t, r.ed.Open("a.go", Lines{}), "Open")
	stoppedErr(t, r.ed.Send(), "Send")
	stoppedErr(t, r.ed.FileChanged("a.go"), "FileChanged")
	stoppedErr(t, r.ed.Run(ui.Commands()[0].ID), "Run")
	n := len(r.h.seen(EvLook))
	hcEveryMethodButEnd(r.ed)
	time.Sleep(20 * time.Millisecond)
	if got := len(r.h.seen(EvStopped)); got != 1 || len(r.h.seen(EvLook)) != n {
		t.Fatalf("events after the stop: %d EvStopped, an EvLook told: %v", got, len(r.h.seen(EvLook)) != n)
	}

	// The close modal cannot open: the request is refused, saying why.
	r.ed.RequestClose()
	waitFor(t, "the close outcome", func() bool { return outcomes.Load() != nil })
	if o := outcomes.Load().(CloseOutcome); o.Kind != CloseRefused || !strings.Contains(o.Why, "SaveAll") {
		t.Fatalf("RequestClose on a stopped editor: %+v", o)
	}
	if err := r.ed.Close(); !errors.Is(err, ErrUnsaved) {
		t.Fatalf("Close with unsaved text: %v", err)
	}
	if u := r.ed.Unsaved(); len(u) != 1 || u[0] != "a.go" {
		t.Fatalf("Unsaved = %v", u)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := r.ed.SaveAll(ctx)
	if err != nil || len(res) != 1 || res[0].Outcome != FileSaved {
		t.Fatalf("SaveAll after the stop: %+v, %v", res, err)
	}
	if got := st.get("/ws/a.go"); !strings.Contains(got, "x") {
		t.Fatalf("the typed text did not reach the store: %q", got)
	}
	if err := r.ed.Close(); err != nil {
		t.Fatalf("Close after SaveAll: %v", err)
	}
	select {
	case <-r.ed.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done never closed")
	}
	stoppedErr(t, r.ed.Err(), "Err after Done")
}

// hcEveryMethodButEnd is the reviewer's sweep without the calls that end
// the editor (the test ends it itself).
func hcEveryMethodButEnd(e *Editor) {
	_ = e.Reveal("a.go", Lines{From: 1, To: 1})
	_ = e.Turn("x", TurnStarted, "")
	e.Ready()
	e.SetFrame(1, 2, 3, 4)
	e.SetScale(2)
	e.SetHidden(true)
	e.SetHidden(false)
	e.Focus()
	e.Restore()
	e.Blur()
	_ = e.Focused()
	_ = e.State()
	_ = e.Commands()
	e.SetCapture(true)
	e.SetCapture(false)
	_ = e.SetLook(view.Theme{})
	e.SetLookupMode(LookupOff)
	e.StopLookups()
	_ = e.LookupStatus()
}

// Two editors in one process: one stops, the other goes on.
func TestStopIsPerEditor(t *testing.T) {
	hcLax(t)
	a := newRig(t, Options{Root: "/ws", Store: newMemStore(map[string]string{"/ws/a.go": sample})})
	b := newRig(t, Options{Root: "/ws", Store: newMemStore(map[string]string{"/ws/a.go": sample})})
	a.open("a.go", Lines{})
	b.open("a.go", Lines{})
	a.ed.cl.do(func(port.Host, *ui.Workspace) { panic("a's bug") })
	waitFor(t, "a stops", func() bool { return a.ed.fault.Load() != nil })
	b.open("a.go", Lines{From: 2, To: 2})
	if b.ed.Err() != nil || len(b.h.seen(EvStopped)) != 0 {
		t.Fatalf("b caught a's stop: %v", b.ed.Err())
	}
	a.ed.CloseDiscard()
	<-a.ed.Done()
}

// A host Store whose Replace panics: SaveAll's result for that file is a
// failure carrying the panic; the editor goes on (an error result).
type panicReplaceStore struct{ *memStore }

func (panicReplaceStore) Replace(context.Context, string, filestore.Expect, filestore.Hash, []byte, filestore.Options) (filestore.Result, error) {
	panic("host Store.Replace bug")
}

func TestStorePanicIsThatCallsError(t *testing.T) {
	hcLax(t)
	r := newRig(t, Options{Root: "/ws", Store: panicReplaceStore{newMemStore(map[string]string{"/ws/a.go": sample})}})
	r.open("a.go", Lines{})
	r.sf.typeText("y")
	r.state("dirty", func(s State) bool { return s.Dirty })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := r.ed.SaveAll(ctx)
	if err != nil || len(res) != 1 || res[0].Outcome == FileSaved {
		t.Fatalf("SaveAll over a panicking store: %+v, %v", res, err)
	}
	if !strings.Contains(fmt.Sprint(res[0]), "Replace") {
		t.Errorf("the result does not say the store's Replace panicked: %+v", res[0])
	}
	if r.ed.fault.Load() != nil {
		t.Fatalf("a Store panic stopped the editor: %v", r.ed.Err())
	}
	r.ed.CloseDiscard()
}

// The view's goroutine ending on a panic: giosurface reports it through
// the view's OnPanic (ViewOptions.OnPanic, as well as Err: ErrPanic), which
// stops the editor: one EvStopped.
func TestViewPanicStopsEditor(t *testing.T) {
	hcLax(t)
	h := &host{t: t}
	m := &fakeMaker{}
	var onPanic func(what string, r any, stack []byte)
	ed, err := newEditor(Options{Root: "/ws", Store: newMemStore(map[string]string{"/ws/a.go": sample}), OnEvent: h.onEvent},
		func(c port.Client, o surfaceOptions) (surface, error) {
			onPanic = o.OnPanic
			return m.make(c, o)
		})
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	if onPanic == nil {
		t.Fatal("the view was given no OnPanic")
	}
	onPanic("giosurface: the view", "gio bug", []byte("stack"))
	waitFor(t, "EvStopped", func() bool { return len(h.seen(EvStopped)) == 1 })
	if pe := stoppedErr(t, ed.Err(), "Err"); pe.Value != "gio bug" {
		t.Fatalf("reported %+v", pe)
	}
	ed.CloseDiscard()
	<-ed.Done()
}
