// Promise 1: After Done is closed, nothing under StateDir is written or changed
// by this editor again (session.json, the journal, marks; marks.json is the one
// named exception: a write already handed to the OS may land).
package embed

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

type neonBlockingCanvas struct {
	testCanvas
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (c *neonBlockingCanvas) Fill(r port.Rect, col port.Color) {
	c.once.Do(func() { close(c.entered) })
	<-c.release
	c.testCanvas.Fill(r, col)
}

// TestZZNeonDoneOwnWriteRaceWritesSessionAfterDone checks Promise 1 and 3:
// if Close's work checks ownWrite() -> true, then waits on state.wmu (as when
// an earlier poke() session write is still in flight on a slow disk), and Done
// closes at CloseWait + 2 s reporting session.json not written, releasing the
// slow write must not allow final() to write session.json into StateDir after
// Done has closed.
func TestZZNeonDoneOwnWriteRaceWritesSessionAfterDone(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	r.open("a.go", Lines{})
	r.settle()

	// Hold state.wmu as a slow in-flight poke() session write does.
	r.ed.state.wmu.Lock()
	var unlockOnce sync.Once
	unlock := func() { unlockOnce.Do(func() { r.ed.state.wmu.Unlock() }) }
	t.Cleanup(unlock)

	closeOK(t, r.ed)
	// Wait until finish() has passed ownWrite() and entered session.final()
	// (capture sets s.stopped = true before calling s.write, which blocks on wmu).
	waitFor(t, "finish entered session.final", func() bool {
		r.ed.state.mu.Lock()
		defer r.ed.state.mu.Unlock()
		return r.ed.state.stopped
	})

	select {
	case <-r.ed.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("Done never closed while session.final was blocked on wmu")
	}

	atDone := snapTree(t, dir, "marks.json")
	if _, err := os.Stat(filepath.Join(dir, "session.json")); err == nil {
		t.Fatal("premise: session.json already existed at Done")
	}
	if err := r.ed.Err(); !errors.Is(err, ErrNotKept) || !strings.Contains(err.Error(), "session.json") {
		t.Fatalf("Err() at Done = %v, want ErrNotKept naming session.json", err)
	}

	// Now the slow write finishes: nothing may write session.json after Done.
	unlock()
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if now := snapTree(t, dir, "marks.json"); now != atDone {
			t.Fatalf("StateDir changed after Done (session.json written after ownWrite race):\nat Done:\n%s\nlater:\n%s", atDone, now)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

// TestZZNeonDoneWsCloseWritesJournalAfterDone checks Promise 1: when Close's
// work is delayed past Done's bound before ws.Close() (e.g. a slow Frame held
// in client.retire), Done closes and reports StateDir final. Once the Frame
// ends, ws.Close() must not append the open comment box's text into StateDir's
// comments journal after Done.
func TestZZNeonDoneWsCloseWritesJournalAfterDone(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	r.open("a.go", Lines{From: 2, To: 2})
	r.settle()

	// Start typing a comment in the comment box (not yet submitted).
	r.sf.spec("ctrl-alt-C")
	r.typeOK("draft written after done")
	waitFor(t, "comment box has unsaved typing", func() bool {
		var typing bool
		r.sf.on(func(port.Client, port.Host) {
			if ws := r.ed.cl.ws.Load(); ws != nil {
				_, typing = ws.UnsavedNow()
			}
		})
		return typing
	})

	// Run a slow Frame on the view goroutine (holds client.calls, not the input
	// gate, so Close decides immediately while finish() waits in cl.retire()).
	bc := &neonBlockingCanvas{entered: make(chan struct{}), release: make(chan struct{})}
	var relOnce sync.Once
	releaseFrame := func() { relOnce.Do(func() { close(bc.release) }) }
	t.Cleanup(releaseFrame)
	go func() {
		select {
		case r.sf.in <- func() {
			r.sf.c.Frame(&fakeHost{}, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 900, Y: 700}, Scale: 2}, bc, testShaper{W: 8})
		}:
		case <-r.sf.done:
		}
	}()
	select {
	case <-bc.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: blocking Frame never entered")
	}

	closeOK(t, r.ed)
	select {
	case <-r.ed.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("Done never closed while Frame was held")
	}

	atDone := snapTree(t, dir, "marks.json")
	releaseFrame()

	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if now := snapTree(t, dir, "marks.json"); now != atDone {
			t.Fatalf("StateDir changed after Done (ws.Close wrote to comments journal):\nat Done:\n%s\nlater:\n%s", atDone, now)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
