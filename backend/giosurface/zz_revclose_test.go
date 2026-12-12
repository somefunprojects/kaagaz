package giosurface

import (
	"os"
	"reflect"
	"testing"

	"gioui.org/app"
	"gioui.org/io/key"
)

// Review of be-close (R85) at 2232f8e6: the window's close button is asked
// of the client (Options.MayClose) at Gio's ClosingEvent, which Gio hands
// over before the next frame (app.Window.nextEvent: closing before frame).
// The keys and text still waiting in the router for that frame have not
// reached the client when it is asked. The quit's ask takes them first
// (mayTerminate: takeInput); the close button's does not.

func zzAborted(e *app.ClosingEvent) bool {
	return reflect.ValueOf(e).Elem().FieldByName("abort").Bool()
}

// zzRevClose is Main's window over a clean file, its client asked as the
// workspace asks: refused while any text is unwritten. unwrittenAtClose is
// what OnClose found: text it then throws away.
func zzRevClose(t *testing.T) (q *quitSave, c *closer, unwrittenAtClose *bool) {
	t.Helper()
	q, err := newQuitSave(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	q.s.w = new(app.Window) // a refusal asks it for a frame
	lost := new(bool)
	c = newCloser(func() {
		*lost = q.doc.Unwritten()
		q.doc.WaitSave()
		q.doc.Close()
	})
	c.ask = func() bool { return !q.doc.Unwritten() }
	mainCloser.Store(c)
	t.Cleanup(func() { mainCloser.Store(nil) })
	return q, c, lost
}

// BIG (promise 1, R85): text typed just before the close button, still in
// the router (the frame that would deliver it has not run: a slow frame,
// or the click within one vsync of the key), is not seen by the ask. The
// close goes through on the first try; the close path then takes that text
// (takeInput, R73.1) and OnClose throws it away, never having asked.
func TestZZRevCloseButtonSeesTextTypedBeforeIt(t *testing.T) {
	q, c, lost := zzRevClose(t)
	q.router.Queue(key.EditEvent{Range: key.Range{Start: 0, End: 0}, Text: "typed "})
	e := &app.ClosingEvent{}
	q.s.handle(e)
	if zzAborted(e) {
		return // refused: the text is kept, and the person was told
	}
	c.run() // what Main's goroutine does once Gio has closed the window
	if *lost {
		got, _ := os.ReadFile(q.path)
		t.Fatalf("the close button closed at the first try, and the text typed before it was thrown away unasked (on disk %q)", got)
	}
}

// SMALL (promise 3 / R73.1): an edit already in, then cmd-S and the close
// button in the same frame. The quit's ask takes the cmd-S first and quits
// at once (TestR85QuitTakesTheSaveFirst); the close button's ask sees the
// text before the save is asked, refuses, and says "unsaved edits" of a
// file the person has just saved.
func TestZZRevCloseButtonTakesTheSaveFirst(t *testing.T) {
	q, c, _ := zzRevClose(t)
	q.router.Queue(key.EditEvent{Range: key.Range{Start: 0, End: 0}, Text: "new "})
	q.frame()
	if !q.doc.Unwritten() {
		t.Fatal("the rig's edit did not land")
	}
	q.router.Queue(key.Event{Name: "S", Modifiers: key.ModShortcut, State: key.Press})
	e := &app.ClosingEvent{}
	q.s.handle(e)
	if zzAborted(e) {
		t.Fatal("cmd-S then the close button: refused as unsaved, though the save was asked before the close (the quit's ask takes it first)")
	}
	c.run()
	if got, err := os.ReadFile(q.path); err != nil || string(got) != "new old\n" {
		t.Fatalf("the file holds %q (%v)", got, err)
	}
}
