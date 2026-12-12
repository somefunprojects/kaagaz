package embed

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/port"
)

// TestR102ViewJobsNameNothingOnDisk: the host's requests wait for the
// view's goroutine as jobs (client.do), and the view's Frame and Event run
// them before the workspace's own Frame or Event, which is where the
// workspace learned which goroutine is its UI goroutine. After an event
// from another goroutine, a frame's job (FileChanged's CheckDisk: namedThen,
// rel) took the view's goroutine for another one and named the file on
// disk (relDisk: lstat) inside the frame. The workspace is told before the
// jobs run (client.run).
func TestR102ViewJobsNameNothingOnDisk(t *testing.T) {
	if !diskguard.Armed() {
		t.Skip("the guard is armed in TestMain")
	}
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})
	r.settle()
	for round := range 3 {
		diskguard.Take() // what came before
		r.sf.on(func(c port.Client, h port.Host) {
			// the view's goroutine waits here: an event from another one,
			// then the host's request, both before the view's next frame
			done := make(chan struct{})
			go func() {
				defer close(done)
				c.Event(h, port.FocusEvent{Focused: true})
			}()
			<-done
			if err := r.ed.FileChanged("a.go"); err != nil {
				t.Error(err)
			}
		})
		time.Sleep(20 * time.Millisecond) // frames (the fake ticks every 3 ms) run the job
		r.settle()
		for _, h := range diskguard.Take() {
			if !h.Allowed {
				t.Fatalf("round %d: a %s asked the file system: %s %s\n%s", round, h.In, h.Op, h.Path, h.Stack)
			}
		}
	}
}

// TestR102EmbedHostCallsBeforeFirstFrameAreKnown: embed makes its workspace
// off the host's thread (no ui.Config.MadeOnHost), so ui reports a host
// call (Open, DocumentOf, CheckDisk, CloseFile, Opening.Show) made before
// the workspace's first Frame outside EnterUI as "host thread unknown"
// (manager ruling 2026-11-27). The host's requests made at once, before
// any frame, run as the view's jobs inside EnterUI (client.run): none is
// reported.
func TestR102EmbedHostCallsBeforeFirstFrameAreKnown(t *testing.T) {
	if !diskguard.Armed() {
		t.Skip("the guard is armed in TestMain")
	}
	unknown := func(h diskguard.Hit) bool { return h.Op == diskguard.OpHostUnknown }
	diskguard.TakeIf(unknown) // another test's (none expected)
	r := newRig(t, Options{Root: localRoot(t)})
	// at once: the view has had no frame of its workspace yet
	n := len(r.h.seen(EvOpened))
	if err := r.ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	if err := r.ed.FileChanged("a.go"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "EvOpened a.go", func() bool { return len(r.h.seen(EvOpened)) > n })
	r.settle()
	for _, h := range diskguard.TakeIf(unknown) {
		t.Errorf("a host call before the first frame ran outside EnterUI: %s\n%s", h.Path, h.Stack)
	}
}
