package giosurface

import (
	"sync/atomic"
	"testing"
	"time"
)

// Review 7 of the save path (R35 bound 2: nothing of a save is left in the
// user's tree after a clean exit). cmd-Q, the Dock's Quit and a logout are
// clean exits, and since fix 6 they run OnClose (willTerminate). But
// willTerminate gives OnClose terminateWait (5 s) and then returns, and
// AppKit ends the process when it returns: whatever OnClose was still
// doing is killed. What it is doing is Workspace.Close or the -bare
// window's close: waiting for the save in flight (Document.WaitSave) and
// then moving what saves left out of the tree (Tidy). A save that takes
// longer than the wait (a network volume, an external disk that has to
// spin up for the full sync, a very large file) is therefore killed by the
// user's own cmd-S, cmd-Q: the name holds the old text and the
// ".dtsave-…-w" file stays in the user's tree after this clean exit. If
// the kill fell into the sync, the next start offers the text; if it fell
// into the write, the file is torn and never offered (R34): the text the
// user asked to save is then in no file and nothing says so. The window's
// close button and SIGTERM have no such limit (closer.run waits).
// DECISIONS 33 lists the limit as a doubt.
//
// No window and no AppKit here: OnClose stands for the close path with a
// slow save in it, and what is asked is whether the application is told
// "terminate now" before that path has ended. It takes terminateWait and a
// little.
func TestZZRev7TerminationWaitsForTheClosePathToEnd(t *testing.T) {
	var closed atomic.Bool
	c := newCloser(func() {
		time.Sleep(terminateWait + 600*time.Millisecond) // the save in flight is slow
		closed.Store(true)                               // saved, tidied
	})
	mainCloser.Store(c)
	defer mainCloser.Store(nil)
	start := time.Now()
	willTerminate() // returns: the process ends
	defer eventMu.Unlock()
	if !closed.Load() {
		t.Errorf("the application was let go after %v while the close path was still running: a save in flight is killed by cmd-Q and its temporary file stays in the user's tree", time.Since(start).Round(100*time.Millisecond))
	}
	<-c.done // do not leave it running beside the tests that follow
}
