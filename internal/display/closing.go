package display

import (
	"log"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"
)

// sayWait is how long a program that can be quit gives stderr, and the
// logger's lock, to take one line.
const sayWait = 100 * time.Millisecond

var (
	canQuit atomic.Bool
	unsaid  atomic.Int32 // lines given up on and still being written
)

// LogWithoutWaiting is for a program that can be quit (dt, and Main's
// window from its first frame): saying is best effort there, exiting is
// not. A line is given sayWait and no more, also by what a close path waits
// for; while one is still stuck the next are dropped. A reader that has gone
// ends nothing: SIGPIPE is caught, not ignored, which what the program
// starts would inherit. It is the whole program's, and is not undone; a
// program that never calls it (an embedded editor's host) logs as ever.
func LogWithoutWaiting() {
	if !canQuit.Swap(true) {
		signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	}
}

func logLine(line string) {
	if !canQuit.Load() {
		// The writer may be the host's (log.SetOutput): a panic in it never
		// reaches the code that logged (a recover handler, R100).
		if g := guard.Load(); g != nil {
			(*g)(func() { log.Output(4, line) })
			return
		}
		log.Output(3, line)
		return
	}
	if unsaid.Load() > 0 {
		return
	}
	run := spawn.Load()
	if run == nil { // safego not linked: no goroutine of ours, the line is written in place
		log.Output(3, line)
		return
	}
	done := make(chan struct{})
	(*run)(func() {
		defer close(done)
		log.Output(2, line)
	})
	select {
	case <-done:
	case <-time.After(sayWait):
		unsaid.Add(1)
		(*run)(func() { <-done; unsaid.Add(-1) })
	}
}

// spawn starts fn on a goroutine of its own, guarded (R100: a panic in the
// log's writer, which a host may have set, never ends the process).
// internal/safego sets it: it logs through this package, so this package
// cannot import it, and holds no `go` statement of its own.
var spawn atomic.Pointer[func(func())]

// SetSpawn is internal/safego's: how this package starts a goroutine.
func SetSpawn(fn func(func())) { spawn.Store(&fn) }

// guard runs a write of the log's in place, guarded (internal/safego's).
var guard atomic.Pointer[func(func())]

// SetGuard is internal/safego's: how this package guards a write it makes
// in place.
func SetGuard(fn func(func())) { guard.Store(&fn) }
