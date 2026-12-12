package view

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// h6: the caret's blink is timed by one clock, the frame's. A start made
// between frames (focus, a key) takes the next frame's time, so whatever
// distance lies between the host's frame clock and the wall's, the frame
// after focus or a keystroke shows the caret, the blink then goes on by the
// frame clock, and it stops 15 s after the last start. Frames are timed by
// hand: no sleep.

func h6Surface(t *testing.T, solid bool) *textsurface.Surface {
	t.Helper()
	doc := NewDocument("one\ntwo\n", buffer.Options{})
	t.Cleanup(doc.Close)
	ed := NewEditor(doc, port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
	ed.NoStats, ed.NoStatus = true, true
	if solid {
		ed.SetTheme(Theme{Code: ed.Font, SolidCaret: true})
	}
	return textsurface.New(ed, textsurface.Options{Cols: 30, Rows: 6}) // focused before any frame
}

func h6Frame(sf *textsurface.Surface, at time.Time) bool {
	sf.Invalidate()
	sf.Frame(at)
	return hasCaret(sf.Grid())
}

var h6Offsets = []time.Duration{0, 100 * time.Millisecond, 700 * time.Millisecond, 1800 * time.Millisecond, 5 * time.Second, time.Minute, -time.Hour}

func TestH6CaretAfterFocusAndKeysWhateverTheClock(t *testing.T) {
	for _, off := range h6Offsets {
		sf := h6Surface(t, false)
		at := time.Now().Add(off)
		if !h6Frame(sf, at) {
			t.Errorf("clock %v: no caret in the first frame after focus", off)
		}
		if h6Frame(sf, at.Add(800*time.Millisecond)) {
			t.Errorf("clock %v: the caret does not blink (on 800 ms after its start)", off)
		}
		for i := range 3 {
			at = at.Add(900 * time.Millisecond)
			sf.Type("x")
			if !h6Frame(sf, at) {
				t.Errorf("clock %v: no caret in the frame after keystroke %d", off, i)
			}
		}
	}
}

// Typing at 10 keys a second for 20 s, then 16 s idle: the caret is drawn
// after every key, blinks once idle, and the redraws stop.
func TestH6TypingThenIdleStopsTheRedraws(t *testing.T) {
	for _, off := range h6Offsets {
		sf := h6Surface(t, false)
		base := time.Now().Add(off)
		h6Frame(sf, base)
		var at time.Time
		for i := range 200 {
			at = base.Add(time.Duration(i) * 100 * time.Millisecond)
			sf.Type("x")
			if !h6Frame(sf, at) {
				t.Fatalf("clock %v: key %d, no caret", off, i)
			}
		}
		if sf.WakeAt().IsZero() {
			t.Errorf("clock %v: no blink right after typing", off)
		}
		if h6Frame(sf, at.Add(700*time.Millisecond)) {
			t.Errorf("clock %v: no blink 700 ms after the last key", off)
		}
		if !h6Frame(sf, at.Add(16*time.Second)) || !sf.WakeAt().IsZero() {
			t.Errorf("clock %v: 16 s idle: caret %v, still asks a redraw at %v", off, hasCaret(sf.Grid()), sf.WakeAt())
		}
	}
}

// The frame clock jumping forward and back in the middle of a blink.
func TestH6ClockJumps(t *testing.T) {
	sf := h6Surface(t, false)
	at := time.Now()
	h6Frame(sf, at)
	if h6Frame(sf, at.Add(700*time.Millisecond)) {
		t.Fatal("no blink")
	}
	back := at.Add(-5 * time.Second)
	if !h6Frame(sf, back) {
		t.Error("the clock went back 5 s: the blink starts again, caret drawn")
	}
	if h6Frame(sf, back.Add(700*time.Millisecond)) {
		t.Error("after the jump back: no blink")
	}
	if !h6Frame(sf, back.Add(100*time.Second)) || !sf.WakeAt().IsZero() {
		t.Errorf("a jump 100 s forward: caret %v, redraw at %v (want solid, none)", hasCaret(sf.Grid()), sf.WakeAt())
	}
	sf.Type("x")
	if !h6Frame(sf, back.Add(100*time.Second)) || sf.WakeAt().IsZero() {
		t.Error("a key after the jump: the caret and its blink")
	}
}

// SolidCaret: drawn in every frame, never a timed redraw for it.
func TestH6SolidCaret(t *testing.T) {
	sf := h6Surface(t, true)
	at := time.Now().Add(time.Minute)
	for _, d := range []time.Duration{0, 700 * time.Millisecond, 1800 * time.Millisecond, 5 * time.Second} {
		if !h6Frame(sf, at.Add(d)) || !sf.WakeAt().IsZero() {
			t.Errorf("%v: caret %v, redraw at %v", d, hasCaret(sf.Grid()), sf.WakeAt())
		}
	}
	sf.Type("x")
	if !h6Frame(sf, at.Add(6*time.Second)) || !sf.WakeAt().IsZero() {
		t.Errorf("after a key: caret %v, redraw at %v", hasCaret(sf.Grid()), sf.WakeAt())
	}
}

func hasCaret(g *textsurface.Grid) bool {
	for _, c := range g.Cells {
		for _, m := range c.Marks {
			if m.Kind == textsurface.MarkCaret {
				return true
			}
		}
	}
	return false
}
