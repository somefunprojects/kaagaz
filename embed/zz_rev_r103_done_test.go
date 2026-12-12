package embed

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// Reviewer tests for R103's "no OnEvent after Done" change (cceaff98):
// finish now waits for the dispatcher's goroutine (<-e.ev.gone) before it
// lets go of StateDir and the Book. A host callback under way therefore
// holds up everything after it, not only Done.

// revR103Editor makes an editor on the fake view with the given OnEvent,
// opened on a.go.
func revR103Editor(t *testing.T, o Options) *Editor {
	t.Helper()
	m := &fakeMaker{}
	ed, err := newEditor(o, m.make)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	return ed
}

func revR103Done(t *testing.T, ed *Editor) {
	t.Helper()
	if ed == nil {
		return
	}
	_ = ed.Close()
	select {
	case <-ed.Done():
	case <-time.After(20 * time.Second):
		t.Error("Close did not finish")
	}
}

// TestRevR103ReopenOnHostThreadNotHeldByOnEvent: the host's OnEvent is
// waiting for the host's UI thread (a Fyne host's fyne.DoAndWait; the
// thread is busy), and on that thread the host closes the editor and makes
// the next one on the same StateDir (closing a tab and opening its
// successor, or Sleep's wake). New waits on the host's thread for the
// closing editor to let go of StateDir (handNow, 1 s), and since R103 the
// closing editor lets go only after the host's OnEvent returned, which
// waits for this very thread: the host's UI thread freezes for handNow.
// Before cceaff98 finish did not wait for the dispatcher and New took
// milliseconds.
func TestRevR103ReopenOnHostThreadNotHeldByOnEvent(t *testing.T) {
	loadbudget.Watch(t)
	root, dir := stateRoot(t)
	inEvent := make(chan struct{})
	release := make(chan struct{}) // the host's UI thread is free again
	var once sync.Once
	ed := revR103Editor(t, Options{Root: root, StateDir: dir, OnEvent: func(ev Event) {
		once.Do(func() {
			close(inEvent)
			<-release // fyne.DoAndWait: waits for the host's UI thread
		})
	}})
	select {
	case <-inEvent:
	case <-time.After(10 * time.Second):
		t.Fatal("no event came")
	}
	var next *Editor
	defer func() { revR103Done(t, next) }()
	defer close(release)

	// The host's UI thread, from here until release.
	if err := ed.Close(); err != nil {
		t.Fatalf("Close of a clean editor: %v", err)
	}
	start := time.Now()
	m := &fakeMaker{}
	n, err := newEditor(Options{Root: root, StateDir: dir}, m.make)
	took := time.Since(start)
	if err != nil {
		t.Fatalf("New on the same StateDir: %v", err)
	}
	next = n
	if took > loadbudget.Budget(500*time.Millisecond) { // before cceaff98: 130-160 ms (Close's own work; a separate matter)
		t.Errorf("New on the host's UI thread took %v after Close: the closing editor held StateDir until the host's OnEvent (waiting for this thread) returned; a host freeze", took)
	}
}

// TestRevR103CloseFromOnEventThenDone: OnEvent may call any Editor method,
// Close included (doc.go), and a host that then waits for Done in the same
// callback (to reopen, or to report the editor's Err) now waits the whole
// CloseWait: finish waits for the dispatcher, which is this callback.
// Done then closes by the CloseWait timer ("gave up waiting"), not because
// Close's work ended.
func TestRevR103CloseFromOnEventThenDone(t *testing.T) {
	loadbudget.Watch(t)
	var edp atomic.Pointer[Editor]
	took := make(chan time.Duration, 1)
	var once sync.Once
	ed := revR103Editor(t, Options{Root: localRoot(t), CloseWait: 3 * time.Second, OnEvent: func(ev Event) {
		if ev.Kind != EvOpened {
			return
		}
		once.Do(func() {
			e := edp.Load()
			for e == nil {
				time.Sleep(time.Millisecond)
				e = edp.Load()
			}
			if err := e.Close(); err != nil {
				t.Errorf("Close from OnEvent: %v", err)
			}
			start := time.Now()
			select {
			case <-e.Done():
			case <-time.After(10 * time.Second):
			}
			took <- time.Since(start)
		})
	}})
	edp.Store(ed)
	select {
	case d := <-took:
		if d > loadbudget.Budget(500*time.Millisecond) {
			t.Errorf("Done came %v after Close called from OnEvent: Close's work waited for the callback that waits for it (CloseWait 3 s)", d)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("no EvOpened")
	}
	select {
	case <-ed.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("not done")
	}
}
