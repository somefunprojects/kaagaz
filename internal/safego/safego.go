// Package safego is the one place in ui, agentport, embed, embed/fyne and
// backend/giosurface (and their subpackages) that starts a goroutine. A panic on a goroutine nobody
// recovers ends the process, and with it every unsaved text in the editor;
// so every goroutine they start goes through Go, which recovers and reports
// the panic instead. Source tests (ui/nogo_test.go,
// agentport/zz_nogo_test.go, embed's zz_hostcrash_callbacks_test.go and
// embed/nogo_test.go, which covers embed/fyne and backend/giosurface too)
// fail on any other `go` statement there; this file is outside those
// trees, so none needs an exception for it.
package safego

import (
	"fmt"
	"runtime/debug"
	"sync"
	"sync/atomic"

	"github.com/somefunprojects/kaagaz/internal/display"
)

// display starts its goroutines (a log line given a bounded wait) through
// this package's guard; a panic there (the log's writer) has nowhere to be
// logged, so it is dropped.
func init() {
	drop := func(string, any, []byte) {} // the log's writer panicked: there is nowhere to say so
	display.SetSpawn(func(fn func()) { Go("display: writing a log line", drop, fn) })
	display.SetGuard(func(fn func()) { Run("display: writing a log line", drop, fn) })
}

// ServiceDown reports that a shared service (gopls's client, git object
// reads, the X11 loops, the key hook) stopped on a panic: the service has
// marked itself dead for the process, and its features go absent. The
// panic is logged and handed to the process's report (SetUnowned), which
// an embedded editor's host hears through every live editor, once each:
// report and run, never a stop (R100). A dead service does not restart by
// itself.
func ServiceDown(service, what string, r any, stack []byte) {
	display.Logf("internal error in %s (%s stopped): %v\n%s", what, service, r, display.Lines(stack))
	if fn := unowned.Load(); fn != nil {
		Run("the process's report of a panic", func(string, any, []byte) {}, func() { (*fn)(service, what, r, stack) })
	}
}

// Unowned is the handler for a goroutine of shared code that serves no
// one owner and is no service of its own: ServiceDown of "shared code".
// Code with an owner passes the owner's handler instead; nil is for
// programs, not for the packages an embedded editor runs (embed's source
// test).
func Unowned(what string, r any, stack []byte) { ServiceDown("shared code", what, r, stack) }

var unowned atomic.Pointer[func(service, what string, r any, stack []byte)]

// SetUnowned sets what ServiceDown (and Unowned) hand a panic to, after
// logging it.
func SetUnowned(fn func(service, what string, r any, stack []byte)) { unowned.Store(&fn) }

// Go runs fn on a new goroutine. A panic in fn is recovered and handed to
// onPanic with its stack (or logged, if onPanic is nil); it never reaches
// the runtime. what names the goroutine in that report.
func Go(what string, onPanic func(what string, r any, stack []byte), fn func()) {
	go Run(what, onPanic, fn)
}

// GoDone is Go for a goroutine counted in wg. wg.Done is deferred around
// the panic's report (so it runs when onPanic re-panics too): a Wait that
// returns has heard every report (a Close never returns before them).
func GoDone(wg *sync.WaitGroup, what string, onPanic func(what string, r any, stack []byte), fn func()) {
	go runDone(wg, what, onPanic, fn)
}

func runDone(wg *sync.WaitGroup, what string, onPanic func(what string, r any, stack []byte), fn func()) {
	defer wg.Done()
	Run(what, onPanic, fn)
}

// Run runs fn on the calling goroutine with the same guard as Go.
func Run(what string, onPanic func(what string, r any, stack []byte), fn func()) {
	defer Catch(what, onPanic)
	fn()
}

// Catch is the guard itself, for a function that defers it directly
// (defer safego.Catch(what, onPanic)): a panic in that function is
// recovered and handed to onPanic with its stack (or logged, if onPanic is
// nil), and the function returns normally (its named results as they
// stand, or as onPanic sets them). It must be the deferred call itself:
// recover works only there.
func Catch(what string, onPanic func(what string, r any, stack []byte)) {
	r := recover()
	if r == nil {
		return
	}
	report(what, onPanic, r)
}

// Host is the one wrapper for a call into host code (an Options or
// ClientOptions callback, a fyne.Theme method, a host's Store or Dialer):
// fn runs on the calling goroutine and a panic in it is handed to onPanic
// as the host's (what names the callback; " (the host's)" is added). It is
// Run with that name; it exists so that every host call says so, and the
// source tests (internal/guardscan) find any that does not. Use it inside
// panic handlers too: a host callback called from one must not escape it.
func Host(what string, onPanic func(what string, r any, stack []byte), fn func()) {
	Run(what+" (the host's)", onPanic, fn)
}

// CatchHost is Host's deferred form, for a call that must stay lexically
// direct (embed's R101 scan reads calls out, not closures): defer it
// first, then call the host.
func CatchHost(what string, onPanic func(what string, r any, stack []byte)) {
	r := recover()
	if r == nil {
		return
	}
	report(what+" (the host's)", onPanic, r)
}

// report hands a recovered panic to onPanic, or logs it.
func report(what string, onPanic func(what string, r any, stack []byte), r any) {
	stack := debug.Stack()
	if onPanic == nil {
		display.Logf("internal error in %s: %v\n%s", what, r, display.Lines(stack))
		return
	}
	// onPanic may panic again on purpose (a test that wants the panic to
	// propagate): that one is not recovered.
	onPanic(what, r, stack)
}

// Call runs fn on the calling goroutine and returns a panic in it as an
// *Error instead of letting it unwind.
func Call(what string, fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &Error{What: what, Val: r, Stack: debug.Stack()}
		}
	}()
	return fn()
}

// Error is what a guarded call returns in place of a panic.
type Error struct {
	What  string
	Val   any
	Stack []byte
}

func (e *Error) Error() string { return fmt.Sprintf("internal error in %s: %v", e.What, e.Val) }

// Group is goroutines a caller waits for (fork and join). A panic on one
// is neither fatal nor lost: Wait re-raises the first, with its stack, on
// the caller's goroutine, where the caller's own guard (and owner) has it.
// The others still run to their end.
type Group struct {
	wg    sync.WaitGroup
	mu    sync.Mutex
	first *Error
}

// Go runs fn on a goroutine of the group.
func (g *Group) Go(what string, fn func()) {
	g.wg.Add(1)
	GoDone(&g.wg, what, func(what string, r any, stack []byte) {
		g.mu.Lock()
		if g.first == nil {
			g.first = &Error{What: what, Val: r, Stack: stack}
		}
		g.mu.Unlock()
	}, fn)
}

// Wait waits for every goroutine of the group, then re-raises the first
// panic among them (an *Error), if any.
func (g *Group) Wait() {
	g.wg.Wait()
	g.mu.Lock()
	p := g.first
	g.mu.Unlock()
	if p != nil {
		panic(p)
	}
}
