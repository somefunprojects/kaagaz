package giosurface

import (
	"fmt"
	"runtime"
	"testing"

	"gioui.org/io/key"

	"github.com/somefunprojects/kaagaz/port"
)

func newZZRev2RecheckQuit(t *testing.T) *quitSave {
	t.Helper()
	q, err := newQuitSave(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { q.doc.Close() })
	gate := newWakeGate()
	gate.close() // no real app.Window; keep timed wakes silent
	q.s.inval = gate
	return q
}

// Attack 2 (BIG): A Stroke told while the client does not have the keyboard
// (s.toldFocus == false) now gets ZERO KeyReleases when key.FocusEvent{true}
// follows in the same drain(). Gio's app/window.go queues key.FocusEvent{false}
// on blur (which sets s.keyFocus=false while Router keeps state.focus==s) and
// key.FocusEvent{true} on focus gain; drain() puts the unfocused Stroke in
// s.stroked, then FocusEvent{true} flips s.toldFocus=true without releasing
// s.stroked, so drain()'s defer (!s.toldFocus) skips letGo().
func TestZZRev2RecheckUnfocusedStrokeBeforeFocusGainGetsZeroReleases(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS: drain stroked / defer letGo")
	}
	q := newZZRev2RecheckQuit(t)
	rec := &relRecorder{Client: q.s.client}
	q.s.client = rec

	// Lose focus as Gio's window.go does: ConfigEvent{false} + FocusEvent{false}.
	q.s.setPlatformFocus(false)
	q.router.Queue(key.FocusEvent{Focus: false})
	q.frame()
	rec.got = nil

	// Press A while unfocused, then regain focus before the next frame.
	q.router.Queue(key.Event{Name: "A", Modifiers: key.ModCommand, State: key.Press})
	q.s.setPlatformFocus(true)
	q.router.Queue(key.FocusEvent{Focus: true})
	q.frame()
	q.frame()

	want := "[S A 8 K A F true]"
	if got := fmt.Sprint(rec.got); got != want {
		t.Fatalf("unfocused Stroke followed by FocusEvent{true} in same drain: client got %s, want %s (stroked=%v)",
			got, want, q.s.stroked)
	}
}

// Attack 1 / R73.2 (BIG): When closeBegun() turns true during an unfocused
// drain(), the loop returns early at `if s.short || s.ofMain && closeBegun()`,
// but drain()'s defer still runs letGo() and delivers a KeyRelease to the
// client AFTER close has begun and OnClose has already run.
func TestZZRev2RecheckCloseBegunDuringUnfocusedDrainSendsKeyRelease(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS: drain stroked / defer letGo")
	}
	q := newZZRev2RecheckQuit(t)
	q.s.setPlatformFocus(false)
	q.frame()

	c := &closingClient{Client: q.s.client, close: newCloser(nil)}
	rec := &relRecorder{Client: c}
	q.s.client = rec
	mainCloser.Store(c.close)
	defer mainCloser.Store(nil)

	q.router.Queue(
		key.Event{Name: "K", Modifiers: key.ModCommand, State: key.Press},
		key.Event{Name: "A", Modifiers: key.ModCommand, State: key.Press},
	)
	q.frame()

	if c.keys != 1 {
		t.Fatalf("delivered %d keys before close, want 1", c.keys)
	}
	if c.after != 0 {
		t.Fatalf("R73.2 violated: %d event(s) reached client after close began; client got %s, want [S K 8]",
			c.after, fmt.Sprint(rec.got))
	}
}

type panicOnBReleaseRec struct {
	relRecorder
	panicked bool
}

func (r *panicOnBReleaseRec) Event(h port.Host, e port.Event) {
	r.relRecorder.Event(h, e)
	if kr, ok := e.(port.KeyRelease); ok && kr.Rune == 'B' && !r.panicked {
		r.panicked = true
		panic("client panic on KeyRelease B")
	}
}

// Attack 1 (SMALL): letGo() calls clear(s.stroked) after its loop. If the
// client panics on KeyRelease B during a FocusEvent{false} inside drain(),
// tellFocus() has already flipped s.toldFocus=false, so drain()'s defer runs
// letGo() a second time while unwinding, releasing already-released A twice
// and re-entering the panicking client.
func TestZZRev2RecheckPanicInFocusLossLetGoReleasesKeyTwice(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS: drain defer letGo on panic")
	}
	q := newZZRev2RecheckQuit(t)
	rec := &panicOnBReleaseRec{relRecorder: relRecorder{Client: q.s.client}}
	q.s.client = rec

	q.router.Queue(
		key.Event{Name: "A", Modifiers: key.ModCommand, State: key.Press},
		key.Event{Name: "B", Modifiers: key.ModCommand, State: key.Press},
	)
	q.frame()
	q.router.Queue(key.FocusEvent{Focus: false})

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		q.frame()
	}()
	if recovered == nil {
		t.Fatal("expected client panic on KeyRelease B")
	}
	want := "[S A 8 S B 8 K A K B]"
	if got := fmt.Sprint(rec.got); got != want {
		t.Fatalf("panic during focus-loss letGo inside drain: client got %s, want %s (stroked=%v)",
			got, want, q.s.stroked)
	}
}
