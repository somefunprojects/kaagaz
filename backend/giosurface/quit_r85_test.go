package giosurface

import (
	"os"
	"reflect"
	"testing"

	"gioui.org/app"
	"gioui.org/io/key"
)

// R85: the person's quit and window close are asked of the client before
// the close begins (Options.MayClose). These are the parts without Cocoa:
// applicationShouldTerminate: calls mayTerminate, and a logout never
// reaches it (quit_darwin.m).

// askLike is the workspace's rule on one document (R85a): refused while
// it has unwritten text (the prompt asks), however often asked.
func askLike(q *quitSave, asked *int) func() bool {
	return func() bool {
		*asked++
		return !q.doc.Unwritten()
	}
}

func eventMuFree(t *testing.T) {
	t.Helper()
	if !eventMu.TryLock() {
		t.Fatal("eventMu is still held: no event would be handled again")
	}
	eventMu.Unlock()
}

// cmd-S then cmd-Q in one frame: the client gets the cmd-S before it is
// asked, so the save is under way and nothing is unsaved: the quit goes on
// at the first try, and the save is on disk when the close path ends.
func TestR85QuitTakesTheSaveFirst(t *testing.T) {
	q, err := newQuitSave(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	asked := 0
	q.close.ask = askLike(q, &asked)
	mainCloser.Store(q.close)
	defer mainCloser.Store(nil)
	q.router.Queue(
		key.EditEvent{Range: key.Range{Start: 0, End: 0}, Text: "new "},
		key.Event{Name: "S", Modifiers: key.ModShortcut, State: key.Press},
	)
	if !mayTerminate() || asked != 1 {
		t.Fatalf("refused (asked %d) though the save was asked with the quit", asked)
	}
	eventMuFree(t)
	willTerminate() // AppKit goes on: the termination
	eventMu.Unlock()
	if got, err := os.ReadFile(q.path); err != nil || string(got) != "new old\n" {
		t.Fatalf("the file holds %q (%v)", got, err)
	}
}

// Text typed after the cmd-S: every quit is refused (the prompt asks), the
// close has not begun and events go on; when the prompt ends the program,
// the save asked before the quit still lands (R73.1).
func TestR85QuitRefusedEveryTime(t *testing.T) {
	q, err := newQuitSave(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	q.s.w = new(app.Window) // the refusal asks it for a frame
	asked := 0
	q.close.ask = askLike(q, &asked)
	mainCloser.Store(q.close)
	defer mainCloser.Store(nil)
	q.typeSaveType()
	if mayTerminate() {
		t.Fatal("the first quit went through with unsaved text")
	}
	if closeBegun() {
		t.Fatal("a refused quit began the close: no event would reach the client again (R73.2)")
	}
	eventMuFree(t)
	if mayTerminate() || asked != 2 {
		t.Fatalf("the second quit went through (asked %d): only the prompt's answer quits", asked)
	}
	willTerminate() // the prompt's d: the program ends (Quit), OnClose waits for the save
	eventMu.Unlock()
	if got, err := os.ReadFile(q.path); err != nil || string(got) != "new old\n" {
		t.Fatalf("the file holds %q (%v), want the save asked before the quit", got, err)
	}
}

// The window's close button: asked, and aborted when refused; a close the
// program asked for itself (Quit off macOS) or one after the close began
// is not asked.
func TestR85WindowCloseAsked(t *testing.T) {
	no := false
	asked := 0
	c := newCloser(nil)
	c.ask = func() bool { asked++; return no }
	mainCloser.Store(c)
	defer mainCloser.Store(nil)
	defer ownClose.Store(false)

	s := &surface{ofMain: true, w: new(app.Window)}
	e := &app.ClosingEvent{}
	s.handle(e)
	if asked != 1 || !reflect.ValueOf(e).Elem().FieldByName("abort").Bool() {
		t.Fatalf("the close button: asked %d, aborted %v", asked, reflect.ValueOf(e).Elem().FieldByName("abort").Bool())
	}
	no = true
	e = &app.ClosingEvent{}
	s.handle(e)
	if asked != 2 || reflect.ValueOf(e).Elem().FieldByName("abort").Bool() {
		t.Fatal("allowed, yet aborted")
	}
	no = false
	ownClose.Store(true)
	if !mayCloseWindow() || asked != 2 {
		t.Fatal("the program's own close was asked")
	}
	ownClose.Store(false)
	c.begun.Store(true)
	if !mayCloseWindow() || !mayTerminate() || asked != 2 {
		t.Fatal("a close already begun was asked")
	}
}

// A quit cancelled because the event in hand ran past terminateWait: the
// window's goroutine asks the client once that event has ended, so the
// line is said (and the next quit is the close asked again).
func TestR85SlowQuitAskedAfterTheEvent(t *testing.T) {
	q, err := newQuitSave(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	q.s.w = new(app.Window)
	asked := 0
	q.close.ask = askLike(q, &asked)
	mainCloser.Store(q.close)
	defer mainCloser.Store(nil)
	askLater.Store(true)
	q.frame() // the next event the window handles
	q.s.handle(app.ConfigEvent{})
	if asked != 1 || askLater.Load() {
		t.Fatalf("asked %d times after the slow event (want 1), still pending %v", asked, askLater.Load())
	}
}
