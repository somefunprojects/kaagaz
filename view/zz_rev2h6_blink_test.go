package view

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer 2 (h6): the gaps in the builder's blink tests. Focus lost and
// given back on clocks not the wall's; the blink's exact 530 ms phase and
// its wake times on the frame clock; a start made with no paint for an
// hour (a hidden window) taken by the frame that finally comes.

func TestZZRev2H6FocusBackShowsTheCaretOnAnyClock(t *testing.T) {
	for _, off := range h6Offsets {
		sf := h6Surface(t, false)
		at := time.Now().Add(off)
		h6Frame(sf, at)
		sf.Send(port.FocusEvent{Focused: false})
		at = at.Add(700 * time.Millisecond) // the old blink's off phase
		if h6Frame(sf, at) {
			t.Errorf("clock %v: a caret drawn in an editor without the keyboard", off)
		}
		sf.Send(port.FocusEvent{Focused: true})
		if !h6Frame(sf, at) {
			t.Errorf("clock %v: no caret in the first frame after focus came back", off)
		}
		if w := sf.WakeAt(); !w.Equal(at.Add(blinkPeriod)) {
			t.Errorf("clock %v: the blink's wake is %v, want %v (530 ms on the frame clock)", off, w, at.Add(blinkPeriod))
		}
	}
}

func TestZZRev2H6BlinkPhaseOnTheFrameClock(t *testing.T) {
	for _, off := range h6Offsets {
		sf := h6Surface(t, false)
		at := time.Now().Add(off)
		h6Frame(sf, at)
		for i, want := range []bool{true, false, true, false} {
			d := time.Duration(i)*blinkPeriod + blinkPeriod/2
			if got := h6Frame(sf, at.Add(d)); got != want {
				t.Errorf("clock %v: at %v the caret is %v, want %v", off, d, got, want)
			}
			if w := sf.WakeAt(); !w.Equal(at.Add(time.Duration(i+1) * blinkPeriod)) {
				t.Errorf("clock %v: at %v the wake is %v, want the next half period", off, d, w.Sub(at))
			}
		}
		// the last wake before the idle stop, and none from the stop on
		if h6Frame(sf, at.Add(blinkIdleStop)); !sf.WakeAt().IsZero() || !hasCaret(sf.Grid()) {
			t.Errorf("clock %v: at the idle stop the caret is %v and a wake is asked at %v", off, hasCaret(sf.Grid()), sf.WakeAt())
		}
	}
}

// A key typed while no frame comes (the window hidden for an hour): the
// start is pending and the first frame takes it, whatever its clock.
func TestZZRev2H6PendingStartTakenByALateFrame(t *testing.T) {
	for _, off := range h6Offsets {
		sf := h6Surface(t, false)
		at := time.Now().Add(off)
		h6Frame(sf, at)
		sf.Type("x")
		late := at.Add(time.Hour)
		if !h6Frame(sf, late) {
			t.Errorf("clock %v: no caret in the first frame an hour after the key", off)
		}
		if w := sf.WakeAt(); !w.Equal(late.Add(blinkPeriod)) {
			t.Errorf("clock %v: the blink after the late frame wakes at %v, want +530 ms", off, w.Sub(late))
		}
		if h6Frame(sf, late.Add(blinkIdleStop)); !sf.WakeAt().IsZero() {
			t.Errorf("clock %v: the late start's blink does not stop", off)
		}
	}
}
