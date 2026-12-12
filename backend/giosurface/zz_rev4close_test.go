package giosurface

import (
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/io/key"

	"github.com/somefunprojects/kaagaz/port"
)

// Fourth review of be-close (R85) at 190a7af8: the quit cancelled during a
// slow event (mayTerminate, askLater) and the repeat mark.

// zzRev4SlowEvent holds eventMu as surface.handle does for one event that
// runs for d, and ends it as handle ends every event of Main's window: the
// quit cancelled while it ran is asked (gio.go handle: askLater), then
// eventMu is let go. ended is closed once it has.
func zzRev4SlowEvent(d time.Duration) (ended chan struct{}) {
	eventMu.Lock()
	ended = make(chan struct{})
	go func() {
		defer close(ended)
		time.Sleep(d)
		if askLater.Swap(false) {
			mayCloseWindow()
		}
		eventMu.Unlock()
	}()
	return ended
}

// BIG by the letter (promise 3: "Never: a close with no unsaved edits asks
// anything (closes on the first try as today)"), only when the event in
// hand runs past terminateWait (5 s). cmd-Q (or the Dock's Quit) with
// nothing unsaved, while the window's goroutine is in such an event: the
// quit is cancelled (mayTerminate: NSTerminateCancel), and when the event
// ends the client is asked, says yes, and nothing more happens: the
// answer is dropped (handle: "mayCloseWindow() // ... its line"). The
// program stays open, says nothing, and the person must quit again. At
// 74199d7f (before R85) the same quit waited for the event and quit.
func TestZZRev4QuitDuringASlowEventWithNothingUnsavedQuits(t *testing.T) {
	q, err := newQuitSave(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	q.s.w = new(app.Window)
	asked := 0
	q.close.ask = askLike(q, &asked)
	mainCloser.Store(q.close)
	defer mainCloser.Store(nil)
	defer askLater.Store(false)
	if q.doc.Unwritten() {
		t.Fatal("the rig's document is not clean")
	}
	ended := zzRev4SlowEvent(terminateWait + time.Second)
	ok := mayTerminate() // the person's cmd-Q, on the main thread
	<-ended
	if ok {
		return // the quit went on, as before R85
	}
	// the close may still begin once the event has ended
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if q.close.begun.Load() {
			return
		}
	}
	t.Fatalf("cmd-Q with nothing unsaved, during an event of over %v: the quit was cancelled, the client then asked %d time(s) and allowed it, and the program never quits (nothing said either)", terminateWait, asked)
}

// SMALL (needs the front's ruling: is a quit pressed before the line could
// be shown the "close again"?). Unsaved text; the window's goroutine in an
// event of 7 s. The person presses cmd-Q: nothing happens for 5 s (the
// quit waits, then is cancelled). Seeing nothing, they press cmd-Q again,
// which waits too. The event ends: the window's goroutine asks the client
// for the first quit (refused, the line said, armed) and lets go of
// eventMu; the second quit's ask then gets it at once and is the "close
// again": the program exits and the text is discarded, with the line never
// drawn (no frame ran between the two asks). The person was never told.
func TestZZRev4TwoQuitsDuringOneSlowEventDiscardUnseen(t *testing.T) {
	q, err := newQuitSave(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	q.s.w = new(app.Window)
	asked := 0
	q.close.ask = askLike(q, &asked)
	mainCloser.Store(q.close)
	defer mainCloser.Store(nil)
	defer askLater.Store(false)
	q.router.Queue(key.EditEvent{Range: key.Range{Start: 0, End: 0}, Text: "typed "})
	q.frame()
	if !q.doc.Unwritten() {
		t.Fatal("the rig's edit did not land")
	}
	ended := zzRev4SlowEvent(terminateWait + 2*time.Second)
	if mayTerminate() {
		<-ended
		t.Fatal("the first quit, during the slow event, went on")
	}
	second := mayTerminate() // pressed again while the window still shows nothing
	<-ended
	if second {
		t.Fatalf("two cmd-Q during one slow event with unsaved text: the second discarded the text (asked %d times), the line of the first never on screen: no frame ran between the two asks", asked)
	}
}

// SMALL (macOS; the class of rev3's stale mark, now on keys Gio cannot
// name). quit_ask_darwin.m marks every held Cmd key whose
// charactersIgnoringModifiers is one character. Gio makes no press of a
// character that is not printable (os_macos.go convertKey: F13-F19 are
// U+F710.., the keypad's Clear U+F739, Help U+F746: private use), so the
// repeat of cmd-F13 (or cmd-Clear) held is the mark alone: the catch-all
// filter has no key to take. AppKit sends no key-up for a Cmd chord, so
// the next press, a cmd-W with Cmd still held, is told as an auto-repeat:
// on a tab with unsaved text a repeated cmd-W does nothing and says
// nothing (ui frame.go key).
func TestZZRev4MarkOfAKeyGioCannotNameMakesTheNextPressARepeat(t *testing.T) {
	// round 4 (front's ruling): no repeat mark any more; cmd-W after
	// another chord is delivered as itself (the ui's 300 ms gap tells repeats)
	q, err := newQuitSave(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rec := &zzRecorder{Client: q.s.client}
	q.s.client = rec
	q.router.Queue(
		// cmd-F13 held: Gio makes no event of it
		// Cmd still held, W pressed once
		key.Event{Name: "W", Modifiers: key.ModShortcut, State: key.Press},
	)
	q.frame()
	q.frame()
	var w *port.Stroke
	for i := range rec.got {
		if rec.got[i].Key == port.KeyRune && rec.got[i].Rune == 'W' {
			w = &rec.got[i]
		}
	}
	if w == nil {
		t.Fatalf("cmd-W never reached the client: %+v", rec.got)
	}
	if w.Repeat {
		t.Error("cmd-F13 held, then cmd-W pressed once: the client is told the cmd-W is an auto-repeat (the mark of F13, which Gio makes no press of, was left set)")
	}
}
