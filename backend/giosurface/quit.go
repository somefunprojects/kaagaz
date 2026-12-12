package giosurface

import (
	"os"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/app"
	"gioui.org/io/system"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
)

// The clean exits of a program that runs Main. Options.OnClose is the
// client's close path (finish saves, keep drafts), and "the window closed"
// is only one way a program ends cleanly. Before this file it was the only one that ran OnClose: on
// macOS cmd-Q, the Dock's Quit and a logout are -[NSApplication terminate:]
// (Gio binds the key in its menu), which ends the process from inside
// AppKit without closing the window, so Gio's loop never saw a
// DestroyEvent and OnClose never ran (save review 6, finding 2).
//
// OnClose now runs exactly once, on whichever of these comes first:
//
//   - the window closes (the goroutine that ran it calls OnClose, as before);
//   - the application terminates (macOS: quit_darwin.m observes
//     NSApplicationWillTerminateNotification and calls back on the main
//     thread; the process exits there once OnClose has returned, without
//     going back to AppKit: see dtqWillTerminate);
//   - Quit is called (a client's signal handler): on macOS the main thread
//     takes what was queued before the call and then does as a termination
//     does (askQuit); elsewhere the window is asked to close, the first case.
//
// Input from before the quit comes first (R73.1): the keys, text and clicks
// still waiting in Gio's router for a frame, a cmd-S among them, reach the
// client before OnClose runs, so the save the person asked for is one that
// OnClose waits for (takeInput).
//
// An embedded view (NewView) is not concerned: its host owns the
// application and closes the view itself.

// closer runs a window's OnClose once.
type closer struct {
	fn    func()
	ask   func() bool // Options.MayClose; nil: always
	once  sync.Once
	begun atomic.Bool   // the input from before the quit is in: no further event (R73.2)
	done  chan struct{} // closed when fn has returned
}

func newCloser(fn func()) *closer { return &closer{fn: fn, done: make(chan struct{})} }

// run is the close of a caller that has the window to itself: the window's
// goroutine once its loop has ended, or a termination holding eventMu while
// the main thread waits for it. Nobody else is in Gio's router then.
func (c *closer) run() { c.runAfter(takeInput) }

// runAfter is OnClose after input, both once, and after them what input
// missed: saying never stops the close path nor precedes the save.
func (c *closer) runAfter(input func() (missed string)) {
	c.once.Do(func() {
		defer close(c.done)
		display.LogWithoutWaiting()
		missed := input()
		c.begun.Store(true)
		if c.fn != nil {
			c.fn()
		}
		if missed != "" {
			display.Logf("closing: %s", missed)
		}
	})
	<-c.done
}

// ownClose is set when the program closes its window itself (Quit off
// macOS asks the window to close): that close is not the person's gesture,
// and the client is not asked whether it may (mayCloseWindow).
var ownClose atomic.Bool

// mayCloseWindow is the person's close of Main's window, asked of the
// client (Options.MayClose) on the window's goroutine, under eventMu,
// before the close begins. Gio hands the close over ahead of the frame
// that would deliver the keys still in its router, so the client first
// gets them (takeInput), as at a quit: text typed just before the click is
// asked about, and a cmd-S with it is a save under way. A close the
// program asked for itself, or one after the close began, is not asked.
func mayCloseWindow() bool {
	c := mainCloser.Load()
	if c == nil || c.ask == nil || ownClose.Load() || c.begun.Load() {
		return true
	}
	ok := askTaken(c)
	if lateQuit.Swap(false) && ok {
		// the quit cancelled while an event ran, allowed now: it ends as a
		// termination does (OnClose here, the input already taken), then
		// the window closes, which exits
		c.runAfter(func() string { return "" }) // begun: the window's own close is not asked (handle)
		if s := mainSurface.Load(); s != nil && s.w != nil {
			safego.Go("giosurface: the quit's close", exitOnPanic, func() { s.w.Perform(system.ActionClose) })
		}
	}
	return ok
}

// askLater: a quit was cancelled because the event in hand did not end in
// time; the window's goroutine asks the client after it (surface.handle):
// refused, the line is said; allowed (lateQuit), the program quits.
var askLater, lateQuit atomic.Bool

// askTaken gives the client the input from before the close and asks it;
// eventMu is held. The take swallowed the client's own asks for a frame, so
// one is asked for: not here, for on macOS a redraw asked on the main
// thread delivers Gio's events at once, into a window whose goroutine
// waits for eventMu (the hang of be-close review: a refused cmd-Q froze).
// Refused, the window comes forward (unminimised, the application
// unhidden and active), so that the line is seen, as other editors show
// their question.
func askTaken(c *closer) bool {
	takeInput()
	s := mainSurface.Load()
	if s != nil {
		s.dispatching = true // the client's own asks for a frame are this one's (below), never Gio's inline delivery
	}
	ok := c.ask()
	if s != nil {
		s.dispatching = false
	}
	if s != nil && s.w != nil {
		s.asked.Store(true)
		safego.Go("giosurface: the quit's answer", safego.Unowned, func() {
			if !ok {
				s.w.Perform(system.ActionRaise)
			}
			s.invalidate()
		})
	}
	return ok
}

// mayTerminate is the person's quit (macOS: cmd-Q, the Dock's Quit; not a
// logout, quit_darwin.m), asked of the client before the termination
// begins, on the main thread, which then answers AppKit (false: the quit is
// cancelled, and the program goes on as before it). The input from before
// the quit reaches the client first, AppKit's own queue (sendQueued) and
// then Gio's (askTaken), so that a cmd-S pressed with the cmd-Q is a save
// under way, not unsaved text (R73.1), and keys typed in a slow frame are
// asked about. It holds eventMu as a termination does: no event or frame
// runs beside the ask.
// If the event in hand does not end within terminateWait, the quit is
// cancelled (never unasked with unsaved text): the client is asked when
// that event has ended (askLater): it says why, or, allowed, the program
// quits then.
func mayTerminate() bool {
	c := mainCloser.Load()
	if c == nil || c.ask == nil || c.begun.Load() {
		return true
	}
	sendQueued() // AppKit's own queue first, into Gio's router: no lock held, Gio may deliver
	locked := eventMu.TryLock()
	for end := time.Now().Add(terminateWait); !locked && time.Now().Before(end); locked = eventMu.TryLock() {
		time.Sleep(2 * time.Millisecond)
	}
	if !locked {
		askLater.Store(true)
		lateQuit.Store(true)
		return false
	}
	defer eventMu.Unlock()
	if c.begun.Load() {
		return true
	}
	return askTaken(c)
}

// mainCloser is the closer of the window Main opened; mainWindow that
// window, once Run has made it; mainSurface its surface, once it has built
// a frame (until then it has no input).
var (
	mainCloser  atomic.Pointer[closer]
	mainWindow  atomic.Pointer[app.Window]
	mainSurface atomic.Pointer[surface]
)

// closeBegun is the flag of R73.2: the client of Main's window gets nothing
// more.
func closeBegun() bool {
	c := mainCloser.Load()
	return c != nil && c.begun.Load()
}

// takeInput gives the client what waits in Gio's router for the next
// frame, as that frame would have.
func takeInput() (missed string) {
	if s := mainSurface.Load(); s != nil {
		s.dispatching = true // a redraw is asked of no one: there is no next frame
		s.taking, s.short = true, false
		s.drain()
		if s.short {
			missed = "a copy or cut could not reach the clipboard: the keys after it were not taken (a save asked with them is not done)"
		}
		s.dispatching, s.taking, s.short = false, false, false
	}
	return missed
}

// missInput is the close of a caller that cannot touch the router (the
// event in hand, or the main thread, has it): said when OnClose has run,
// as a failed close is.
func missInput() (missed string) {
	if mainSurface.Load() != nil {
		missed = "the window did not answer: the last keys before the quit were not taken (a save asked with them is not done)"
	}
	return missed
}

// eventMu is held by a window's goroutine while it handles one event
// (surface.loop). OnClose was promised to run "on the goroutine that ran
// the window, so it never races a frame or an event"; when the application
// terminates it runs on the main thread instead, and this keeps the
// promise's second half: it waits for the event in hand, and no further
// event is handled afterwards. It is only ever tried, never waited on: the
// one other holder is a termination, which keeps it, so an event that does
// not get it is dropped (surface.handle). Waiting there would hold the main
// thread for good, which waits in Gio for every event to be handled.
var eventMu sync.Mutex

const (
	// terminateWait: how long a terminating application waits for the
	// event in hand before it runs OnClose regardless (a handler that does
	// not come back must not keep the close path from running). OnClose
	// itself is waited for without a limit: see willTerminate.
	terminateWait = 5 * time.Second
	// quitWait: how long Quit waits for the window to close before it
	// runs OnClose itself and exits.
	quitWait = 3 * time.Second
)

// willTerminate is the application's last call before the process ends
// (macOS: on the main thread, from the notification). It never unlocks
// eventMu: the process is over, and the window's goroutine must not handle
// another event with its client closed.
//
// It returns only when OnClose has returned. The process ends the moment
// it does (dtqWillTerminate), and what OnClose is doing then is the user's save: a
// limit here (it was 5 s) killed a save that took longer (a network
// volume, a disk that has to spin up, a very large file) in the middle of
// its write, with the old text under the name and a torn temporary file in
// the user's tree (save review 7). The window's close button and a signal
// never had a limit either. A close path that never ends keeps the
// application from quitting; the user can still force it to, which is then
// a kill like any other and loses nothing a kill does not.
func willTerminate() {
	c := mainCloser.Load()
	if c == nil {
		return
	}
	locked := eventMu.TryLock()
	for end := time.Now().Add(terminateWait); !locked && time.Now().Before(end); locked = eventMu.TryLock() {
		time.Sleep(2 * time.Millisecond)
	}
	input := missInput
	if locked {
		input = takeInput
	}
	safego.Go("giosurface: the quit's OnClose", exitOnPanic, func() { c.runAfter(input) })
	<-c.done
}

// Quit ends the program that Main runs as closing its window does: OnClose
// runs, then the process exits with status 0. It may be called from any
// goroutine (a client calls it when it is sent SIGTERM) and returns at
// once; false means Main has no window. If the close has not ended after a
// few seconds (no display to deliver it), OnClose is run from here and the
// process exits; but not over an event in hand, which the main thread and
// the input queued behind it are waiting for: that gets terminateWait more,
// as at a termination.
func Quit() bool {
	c := mainCloser.Load()
	if c == nil {
		return false
	}
	if w := mainWindow.Load(); w != nil {
		askQuit(w)
	}
	safego.Go("giosurface: Quit's fallback", exitOnPanic, func() {
		select {
		case <-c.done:
			return // whoever ran OnClose exits: the window's goroutine or a termination
		case <-time.After(quitWait):
		}
		if !eventMu.TryLock() {
			select {
			case <-c.done:
				return
			case <-time.After(terminateWait):
			}
		}
		c.runAfter(missInput)
		os.Exit(0)
	})
	return true
}

// exitOnPanic is the guard's handler for the goroutines of Main's own
// window and its quit (dt's process, no host's): a panic there cannot be
// gone on from (OnClose may not have run, the process would hang), so it
// ends the program as before, with the stack, through the guard.
func exitOnPanic(what string, r any, stack []byte) {
	display.Fatalf("internal error in %s: %v\n%s", what, r, display.Lines(stack))
}
