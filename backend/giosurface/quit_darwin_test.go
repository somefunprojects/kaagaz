//go:build darwin && !ios

package giosurface

import (
	"sync/atomic"
	"testing"
)

// cmd-Q is -[NSApplication terminate:], which posts
// NSApplicationWillTerminateNotification and ends the process. The observer
// quit_darwin.m installs must turn that notification into OnClose. Posted
// here by hand, so nothing terminates and no window or application is
// needed; that AppKit posts it on cmd-Q is AppKit's documented behaviour
// and is not what this test shows (that takes a window: R30 layer T4).
// The exit that follows OnClose is stubbed here; quit_hang_darwin_test.go
// has the real one, in a process of its own.
func TestTerminateNotificationRunsOnClose(t *testing.T) {
	var n atomic.Int32
	exits := 0
	defer func(f func(int)) { exitProcess = f }(exitProcess)
	exitProcess = func(code int) {
		if code != 0 || n.Load() != 1 {
			t.Errorf("exit %d with OnClose run %d times, want exit 0 after it", code, n.Load())
		}
		exits++
	}
	mainCloser.Store(newCloser(func() { n.Add(1) }))
	defer mainCloser.Store(nil)
	observeTerminate()
	observeTerminate() // once, however often Main is entered
	postWillTerminate()
	if n.Load() != 1 || exits != 1 {
		t.Fatalf("OnClose ran %d times and the process exited %d times after the termination notification", n.Load(), exits)
	}
	eventMu.Unlock() // willTerminate keeps it; the tests that follow need it
	postWillTerminate()
	if n.Load() != 1 {
		t.Fatalf("OnClose ran %d times after a second notification", n.Load())
	}
	eventMu.Unlock()
}
