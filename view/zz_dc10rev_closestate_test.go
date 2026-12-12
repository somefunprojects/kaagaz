package view

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// dc10revParkedOnMu reports whether some goroutine is blocked acquiring a
// mutex inside fn (a "(*Document).Name(" stack frame).
func dc10revParkedOnMu(fn string) bool {
	buf := make([]byte, 1<<20)
	buf = buf[:runtime.Stack(buf, true)]
	for _, g := range strings.Split(string(buf), "\n\n") {
		if strings.Contains(g, fn) && strings.Contains(g, "sync.(*Mutex).Lock") {
			return true
		}
	}
	return false
}

// dc10revStaleCall runs call on its own goroutine so that it reads the
// buffer before a merge applies its text and takes d.mu only after that
// merge has committed: the window the dc10 fix closes for save. The merge
// is held in mergeBeforeCommit (before its Apply), call is started while
// the test holds d.mu and is let go once it is parked on d.mu. With one P,
// the merge's goroutine is made runnable last (runnext), so it applies and
// commits before call's goroutine runs again.
func dc10revStaleCall(t *testing.T, d *Document, frame string, call func()) {
	t.Helper()
	oldSettle := settleRead
	settleRead = 0
	t.Cleanup(func() { settleRead = oldSettle })

	atHook := make(chan struct{})
	release := make(chan struct{})
	var once bool
	mergeBeforeCommit = func(hd *Document) {
		if hd != d || once {
			return
		}
		once = true
		close(atHook)
		<-release
	}
	t.Cleanup(func() { mergeBeforeCommit = nil })

	if !d.MergeDisk(Agent) {
		t.Fatal("setup: MergeDisk did not start")
	}
	select {
	case <-atHook:
	case <-time.After(5 * time.Second):
		t.Fatal("setup: the merge never reached its apply")
	}

	prev := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(prev)

	d.mu.Lock()
	callDone := make(chan struct{})
	go func() {
		defer close(callDone)
		call()
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !dc10revParkedOnMu(frame) {
		if time.Now().After(deadline) {
			d.mu.Unlock()
			close(release)
			t.Fatalf("setup: %s never parked on d.mu", frame)
		}
		runtime.Gosched()
	}
	d.mu.Unlock()  // call's goroutine is woken first ...
	close(release) // ... and the merge's after it, which then runs first
	<-callDone
	runtime.GOMAXPROCS(prev)
	d.WaitSave()
}

// TestZZDc10RevCloseStateAfterMergeCommit: CloseState judges the document
// on a snapshot taken before d.mu (closestate.go), the class the dc10 fix
// closed for save. A merge that brings an agent's change into a clean tab
// and commits in that window leaves the tab clean, the file and the buffer
// equal; CloseState must not then call it unsaved (a close prompt asking
// about text that is on disk), and its answer must be the document's as of
// one moment.
func TestZZDc10RevCloseStateAfterMergeCommit(t *testing.T) {
	// The interleaving rests on the scheduler (one P, runnext): a few
	// attempts, so that a stray preemption cannot hide the window.
	for attempt := range 5 {
		t.Run(fmt.Sprint("attempt", attempt), func(t *testing.T) {
			st := &scriptStore{data: []byte("one\ntwo\nthree\n")}
			d := r1mOpen(t, st)
			st.set("one\ntwo\nTHREE by agent\n")
			d.CheckDisk()
			if !d.CanMergeDisk() {
				t.Fatal("setup: CanMergeDisk=false after disk change")
			}

			var cs CloseState
			dc10revStaleCall(t, d, "(*Document).CloseState(", func() { cs = d.CloseState() })

			if got := d.Buf.Snapshot().Text().String(); got != "one\ntwo\nTHREE by agent\n" {
				t.Fatalf("setup: the merge did not bring the change in: buffer=%q", got)
			}
			if d.Modified() {
				t.Fatal("setup: the tab is modified after a clean merge")
			}
			if cs.Unsaved() || cs.Asks() {
				t.Fatalf("CloseState judged a pre-merge snapshot against the merged document: %+v (Unsaved=%v Asks=%v) for a clean tab whose text is on disk",
					cs, cs.Unsaved(), cs.Asks())
			}
		})
	}
}
