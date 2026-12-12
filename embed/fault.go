package embed

// A panic never ends the host's process (R100). Every goroutine embed
// starts goes through internal/safego (a source test bans any other `go`
// statement here, in embed/fyne and in backend/giosurface), the view's
// entry points into embed (client.Event, Frame, the text input) and every
// exported method (guard_test.go holds each to it) catch their own, and
// each host callback embed calls is called under the same guard. What a
// caught panic does depends on what panicked (front's rulings, 2026-11-26):
//
//   - the editor's own code: the editor stops (stop). Reported once.
//   - a host callback with no result (OnEvent, OpenElsewhere,
//     OnCloseOutcome, HostKey, OnFocus, OnFocusOut, OnHostPress): the
//     host's bug, the editor's state is sound. Reported once (hostFault:
//     EvHostPanic, Err wraps ErrHostPanic); the editor goes on.
//   - a host callback that has an error result (Deliver, every Store
//     method): the panic is that call's error (*PanicError), as ui does
//     for the Store and deliver.go for Deliver; the editor goes on.

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// ErrStopped: the editor stopped on a panic (Err wraps it with the
// *PanicError). Calls that would change the editor return it; the view
// shows one line saying so; Unsaved, SaveAll, DiscardAll, State, Close,
// CloseDiscard, Done and Err still work, and the view still follows
// SetFrame, SetHidden and the focus calls.
var ErrStopped = errors.New("embed: the editor stopped on an internal error")

// ErrHostPanic: one of the host's callbacks panicked (EvHostPanic's Err
// wraps it with the first such *PanicError). The editor went on: the
// callback counts as returned (HostKey: the key not taken), and Err does
// not report it.
var ErrHostPanic = errors.New("embed: a host callback panicked")

// PanicError is a panic the editor caught instead of letting it end the
// process: where (What), the value and the stack of the goroutine it
// happened on. Host is true for a panic inside one of the host's own
// callbacks or its Store.
type PanicError struct {
	What  string
	Value any
	Stack []byte
	Host  bool
}

func (p *PanicError) Error() string {
	who := "internal error"
	if p.Host {
		who = "panic in the host's code"
	}
	return fmt.Sprintf("embed: %s in %s: %v", who, p.What, p.Value)
}

// stopped is the error calls return once the editor stopped; nil before.
func (e *Editor) stopped() error {
	if pe := e.fault.Load(); pe != nil {
		return fmt.Errorf("%w: %w", ErrStopped, pe)
	}
	return nil
}

// panicked is safego's handler for the editor's own code: the editor
// stops. With strict (tests) the panic goes on.
func (e *Editor) panicked(what string, r any, stack []byte) {
	e.stop(&PanicError{What: what, Value: r, Stack: stack})
	if strict.Load() {
		panic(r)
	}
}

// caught is the handler of an exported method's guard (defer
// safego.Catch(name, e.caught(&err)) first in each: guard_test.go): the
// editor stops and the method returns ErrStopped (errp, if it has an error
// result) or the zero values. Set before panicked, which re-panics with
// strict.
func (e *Editor) caught(errp *error) func(what string, r any, stack []byte) {
	return func(what string, r any, stack []byte) {
		e.stop(&PanicError{What: what, Value: r, Stack: stack})
		if errp != nil {
			*errp = e.stopped()
		}
		if strict.Load() {
			panic(r)
		}
	}
}

// wsPanicked is the workspace's OnPanic: a panic in ui's own code (its
// guard on the UI goroutine's entry points, its goroutines) stops the
// editor as one of embed's own does. Never with strict (ui propagates).
func (e *Editor) wsPanicked(what string, r any, stack []byte) { e.ownPanicked(what, r, stack) }

// ownPanicked is the editor's report handed to the code it runs that
// starts goroutines of its own (its documents and buffers through ui,
// filestore.Local's watch, wire's Serve, the view's callbacks): a panic
// there stops this editor, reported once. It never re-panics (strict or
// not): it runs inside those packages' recovery, which must finish (a
// flight's end).
func (e *Editor) ownPanicked(what string, r any, stack []byte) {
	e.stop(&PanicError{What: what, Value: r, Stack: stack})
}

// live is every Editor not yet Done: a shared service that stopped on a
// panic (safego.ServiceDown: gopls's client, git object reads, the X11
// loops, the key hook) is told to each (serviceDown). Front's ruling on
// R100: report and run, never a stop: the boring layer (open, type, save,
// close) survives anything a smart layer does.
var live sync.Map // *Editor -> struct{}

func init() {
	safego.SetUnowned(func(service, what string, r any, stack []byte) {
		live.Range(func(k, _ any) bool {
			k.(*Editor).serviceDown(service, &PanicError{What: what, Value: r, Stack: stack})
			return true
		})
	})
}

// ErrServiceDown: a shared service stopped on a panic (EvServiceDown's Err
// wraps it with the *PanicError). Its features are absent; the editor runs
// on. Err does not report it.
var ErrServiceDown = errors.New("embed: a shared service stopped on an internal error")

// serviceDown reports, once per service, that it stopped: one plain line
// in the editor ("lookups stopped: ...") and EvServiceDown to the host.
// Nothing else changes: files, typing, save and close are untouched.
func (e *Editor) serviceDown(service string, p *PanicError) {
	e.downMu.Lock()
	if e.down == nil {
		e.down = map[string]bool{}
	}
	first := !e.down[service]
	e.down[service] = true
	e.downMu.Unlock()
	if !first || e.fault.Load() != nil {
		return
	}
	e.sayLine(fmt.Sprintf("%s stopped: internal error (%v); editing and saving unaffected", service, p.Value))
	if fn := e.opts.OnEvent; fn != nil {
		ev := Event{Kind: EvServiceDown, State: e.cl.state(), Service: service, Err: fmt.Errorf("%w: %s: %w", ErrServiceDown, service, p)}
		e.ev.post(func() { safego.Host("OnEvent, told EvServiceDown", e.hostPanicked, func() { fn(ev) }) })
	}
}

// hostPanicked is safego's handler around a host callback with no result:
// reported once, the editor goes on; the host's panic never goes on (not
// even with strict: it is not the editor's bug).
func (e *Editor) hostPanicked(what string, r any, stack []byte) {
	e.hostPanic(&PanicError{What: what, Value: r, Stack: stack, Host: true})
}

// hostPanic reports the first host panic, once: logged with its stack and
// told as EvHostPanic. Later ones are counted, not logged (a host whose
// OnEvent panics on every event would log once per keystroke). Err is not
// touched: the editor's own state is sound (front's ruling).
func (e *Editor) hostPanic(p *PanicError) {
	if !e.hostFault.CompareAndSwap(nil, p) {
		e.hostPanics.Add(1)
		return
	}
	display.Logf("%v\n%s", p, display.Lines(p.Stack))
	if fn := e.opts.OnEvent; fn != nil && e.fault.Load() == nil {
		ev := Event{Kind: EvHostPanic, State: e.cl.state(), Err: fmt.Errorf("%w: %w", ErrHostPanic, p)}
		e.ev.post(func() { safego.Host("OnEvent, told EvHostPanic", e.hostAgain, func() { fn(ev) }) })
	}
}

// hostAgain counts a host panic after the first, unlogged (hostPanic).
func (e *Editor) hostAgain(string, any, []byte) { e.hostPanics.Add(1) }

// Fail reports a panic a toolkit adapter (embed/fyne) caught for this
// editor: in its own code (p.Host false) the editor stops, as on one of
// its own (EvStopped, Err, ErrStopped); in a host's callback the adapter
// called (p.Host true) it is reported as the editor's host panics are
// (EvHostPanic, Err) and the editor goes on. Each kind is reported once.
func (e *Editor) Fail(p *PanicError) {
	defer safego.Catch("embed: Editor.Fail", e.caught(nil))
	switch {
	case p == nil:
	case p.Host:
		e.hostPanic(p)
	default:
		e.stop(p)
	}
}

// stop puts the editor in its stopped state, once: the first panic is
// reported (logged with its stack, EvStopped to OnEvent, Err), later ones
// are logged only. It runs after the panicking frames' deferred unlocks
// (safego recovers above them) and takes only the client's job lock, held
// nowhere across a call out. It never blocks.
func (e *Editor) stop(p *PanicError) {
	if !e.fault.CompareAndSwap(nil, p) {
		// Reported once: a stopped view whose drawing panics would log on
		// every frame. Counted only.
		e.stopPanics.Add(1)
		return
	}
	display.Logf("%v\n%s", p, display.Lines(p.Stack))
	// Jobs waiting for the UI goroutine are dropped (each one's onDrop
	// says so), and no more are taken: the workspace is not run again.
	e.cl.drop()
	e.cl.wakeUp() // the view draws the stopped line
	// A close request still waiting (the modal open, never answered now)
	// gets its one outcome.
	e.answerAll(CloseOutcome{Kind: CloseRefused, Why: fmt.Sprintf("%v; SaveAll or DiscardAll, then Close", e.stopped())})
	e.ev.drop() // events from before the stop are not told after it
	if fn := e.opts.OnEvent; fn != nil {
		ev := Event{Kind: EvStopped, State: e.cl.state(), Err: e.stopped()}
		e.ev.post(func() { safego.Host("OnEvent, told EvStopped", e.hostPanicked, func() { fn(ev) }) })
	}
}

// stoppedLine is what the stopped view shows, alone, at its top left.
const stoppedLine = "Editor stopped: internal error; unsaved edits held, save from host"

// drawStopped paints the stopped view: the background and one line.
func drawStopped(f port.FrameInfo, cv port.Canvas, s port.Shaper) {
	cv.Fill(port.R(0, 0, f.Size.X, f.Size.Y), 0x15161aff)
	font := port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}
	l := s.ShapeLine(stoppedLine, []port.FontRun{{Len: len(stoppedLine), Font: font}})
	if l == nil {
		return
	}
	cv.Glyphs(l, 0, len(stoppedLine), port.Point{X: 12, Y: 12 + l.Metrics.Ascent}, 0xe6e6e6ff)
}

// hostStore is the host's Store (Options.Store) as the editor and its
// workspace call it: a panic in any method is that call's error (a
// *PanicError), never the end of the goroutine that made the call. The
// callback Watch is given runs on the host's goroutine: a panic in it is
// the editor's own (it stops). ui finds the host's store through Unwrap.
type hostStore struct {
	s filestore.Store
	e *Editor
}

func (h hostStore) Unwrap() filestore.Store { return h.s }

// CreatesExclusively is the host's store's (rule W, filestore.ExclusiveCreator).
func (h hostStore) CreatesExclusively() bool { return filestore.CreatesExclusively(h.s) }

// ReadsWithoutLinks is the host's store's (R109 amendment, filestore.NoLinkReader).
func (h hostStore) ReadsWithoutLinks() bool { return filestore.ReadsWithoutLinks(h.s) }

// call runs a Store method; a panic in it becomes its error.
func (h hostStore) call(what string, fn func() error) error {
	err := safego.Call(what, fn)
	var se *safego.Error
	if errors.As(err, &se) {
		pe := &PanicError{What: "Store." + what + " (the host's)", Value: se.Val, Stack: se.Stack, Host: true}
		display.Logf("%v\n%s", pe, display.Lines(pe.Stack))
		return pe
	}
	return err
}

func (h hostStore) Read(ctx context.Context, name string) (b []byte, id filestore.Identity, err error) {
	err = h.call("Read", func() (err error) { b, id, err = h.s.Read(ctx, name); return })
	return
}

func (h hostStore) Stat(ctx context.Context, name string) (id filestore.Identity, err error) {
	err = h.call("Stat", func() (err error) { id, err = h.s.Stat(ctx, name); return })
	return
}

func (h hostStore) Replace(ctx context.Context, name string, expect filestore.Expect, new filestore.Hash, content []byte, opt filestore.Options) (r filestore.Result, err error) {
	err = h.call("Replace", func() (err error) { r, err = h.s.Replace(ctx, name, expect, new, content, opt); return })
	if pe := (*PanicError)(nil); errors.As(err, &pe) {
		// The host's Replace panicked: it may have written first, so the
		// save is in doubt, never refused (a ghost if it is retired; the
		// map's row 61). The panic is still this call's error (R100).
		err = fmt.Errorf("%w (%w)", filestore.ErrUnknownOutcome, pe)
	}
	return
}

func (h hostStore) RemoveLeftovers(ctx context.Context, name string) error {
	return h.call("RemoveLeftovers", func() error { return h.s.RemoveLeftovers(ctx, name) })
}

func (h hostStore) Watch(name string, fn func(filestore.Identity)) (cancel func(), err error) {
	guarded := func(id filestore.Identity) {
		safego.Run("embed: a Store.Watch callback", h.e.ownPanicked, func() { fn(id) })
	}
	err = h.call("Watch", func() (err error) { cancel, err = h.s.Watch(name, guarded); return })
	if cancel != nil {
		c := cancel
		cancel = func() { _ = h.call("Watch's cancel", func() error { c(); return nil }) }
	}
	return
}

// dropOutcome is a close request's outcome when the close modal could not
// be opened: the editor closed meanwhile (cancelled: nothing changed), or
// it stopped, and the modal will never come (refused: the host saves or
// discards with SaveAll or DiscardAll, then closes).
func (e *Editor) dropOutcome() CloseOutcome {
	if err := e.stopped(); err != nil && !e.isClosed() {
		return CloseOutcome{Kind: CloseRefused, Why: err.Error() + "; SaveAll or DiscardAll, then Close"}
	}
	return e.endedOutcome(CloseCancelled)
}

// endedOutcome is a close request's outcome when its modal ended without
// the person's answer: if the editor has closed meanwhile (CloseDiscard,
// the host's forced close: nothing else closes over unsaved text), the
// request is answered as closed, never "everything as it was" (the host
// would believe the editor still open); otherwise o.
func (e *Editor) endedOutcome(o CloseKind) CloseOutcome {
	e.mu.Lock()
	closed, dropped := e.closed, len(e.dropped) > 0
	e.mu.Unlock()
	switch {
	case closed && dropped:
		return CloseOutcome{Kind: ClosedDiscarded}
	case closed:
		return CloseOutcome{Kind: Closed}
	}
	return CloseOutcome{Kind: o}
}
