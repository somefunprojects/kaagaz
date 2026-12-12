package giosurface

import (
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/io/key"

	"github.com/somefunprojects/kaagaz/port"
)

// Third review of be-close (R85) at 2d731d33: the macOS repeat mark.
//
// quit_ask_darwin.m puts U+FFFC ahead of the characters of every held Cmd
// key's repeat, for any key AppKit gives one character for. Gio then makes
// two presses of the one event: the mark, then the key. The surface takes
// the mark with a filter of its own that matches every modifier set
// (gio.go drain: repeatMark beside the named keys), but it takes the key
// only if it is one of its filters (the named keys, F2-F4, shortcutKeys).
// A held Cmd chord on any other key (cmd-F5, cmd-shift-] which AppKit gives
// as "}", cmd-space, cmd-F12) is a mark with no key after it: the mark
// stays set, and the next press of anything, with Cmd still held, is told
// as a repeat.

// zzRecorder is a client that records the strokes it gets.
type zzRecorder struct {
	port.Client
	got []port.Stroke
}

func (r *zzRecorder) Event(h port.Host, e port.Event) {
	if k, ok := e.(port.KeyEvent); ok {
		r.got = append(r.got, k)
	}
	r.Client.Event(h, e)
}

// SMALL (macOS, promise 1 seen by the person): cmd-shift-] held a moment
// (a repeat: the mark, then "}", which no filter takes), then, Cmd still
// held, W pressed once: that cmd-W reaches the client as an auto-repeat.
// On a tab with unsaved edits a repeated cmd-W does nothing and says
// nothing (ui frame.go key: "stops at one with unsaved text, saying
// nothing"): the person's deliberate close is swallowed, no line.
func TestZZRev3StaleMarkMakesTheNextPressARepeat(t *testing.T) {
	// round 4 (front's ruling): no platform repeat detection; a press is
	// delivered as itself, and the close's 300 ms gap (ui) tells repeats
	q, err := newQuitSave(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rec := &zzRecorder{Client: q.s.client}
	q.s.client = rec
	for _, held := range []key.Name{"}", key.NameF5, key.NameSpace, key.NameF12} {
		rec.got = nil
		q.router.Queue(
			// the held chord's first press, then one repeat: AppKit's event
			// with the mark ahead of the key's character
			key.Event{Name: held, Modifiers: key.ModShortcut | key.ModShift, State: key.Press},
			key.Event{Name: held, Modifiers: key.ModShortcut | key.ModShift, State: key.Press},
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
			t.Fatalf("held %q: cmd-W never reached the client: %+v", held, rec.got)
		}
		if w.Repeat {
			t.Errorf("held cmd-%q, then cmd-W pressed once: the client is told the cmd-W is an auto-repeat (the mark of the held key, whose own press no filter takes, was left set)", held)
		}
		// end the hold, as letting go of Cmd does
		q.router.Queue(key.Event{Name: key.NameCommand, State: key.Release})
		q.frame()
	}
}

// BIG by the letter (promise 1 "Always", data loss), only when the event in
// hand runs past terminateWait (5 s: a frame or an event that long): cmd-Q
// or the Dock's Quit with unsaved text, while the window's goroutine is in
// such an event, is not asked at all (mayTerminate: "the quit goes on
// unasked"). AppKit is answered NSTerminateNow, the close path waits for
// the event once more and runs OnClose: the unsaved text is gone, and the
// person was never told. A slow window can as well be answered
// NSTerminateCancel (nothing lost; the quit asked again once it answers,
// or a second quit counted as the "close again", as R85 has it); a window
// that never answers is the Force Quit's, which no prompt changes.
func TestZZRev3QuitDuringASlowEventIsAskedNotDiscarded(t *testing.T) {
	q, err := newQuitSave(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	q.s.w = new(app.Window)
	asked := 0
	q.close.ask = askLike(q, &asked)
	mainCloser.Store(q.close)
	defer mainCloser.Store(nil)
	q.router.Queue(key.EditEvent{Range: key.Range{Start: 0, End: 0}, Text: "typed "})
	q.frame()
	if !q.doc.Unwritten() {
		t.Fatal("the rig's edit did not land")
	}
	// the window's goroutine in one slow event, as surface.handle holds it
	eventMu.Lock()
	release, freed := make(chan struct{}), make(chan struct{})
	go func() {
		<-release
		eventMu.Unlock()
		close(freed)
	}()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
		<-freed
		if mainCloser.Load() == q.close && eventMu.TryLock() {
			eventMu.Unlock()
		}
	}()
	done := make(chan bool, 1)
	go func() { done <- mayTerminate() }()
	var ok bool
	select {
	case ok = <-done:
	case <-time.After(terminateWait + 3*time.Second):
		close(release)
		ok = <-done
	}
	if ok && asked == 0 && q.doc.Unwritten() {
		t.Fatalf("cmd-Q during an event of over %v, with unsaved text: the quit went on unasked (NSTerminateNow); the close then throws the text away and the person is never told", terminateWait)
	}
}
