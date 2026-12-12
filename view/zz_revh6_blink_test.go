package view

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// Reviewer (h6): the blink is started on the wall clock (touched, focus,
// and now the first frame) but read on the frame clock (idle := f.Now -
// blinkStart). Whenever the two differ by more than one period and less
// than the 15 s idle stop, the caret's phase right after a start is set by
// the offset, not by the start: a fresh caret or one just typed at can be
// off. A frame clock that is a fixed distance ahead of the wall's is a
// clock that runs at the right rate; the caret should not care.

func revh6Editor(t *testing.T) *textsurface.Surface {
	t.Helper()
	doc := NewDocument("one\ntwo\n", buffer.Options{})
	t.Cleanup(doc.Close)
	ed := NewEditor(doc, port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
	ed.NoStats, ed.NoStatus = true, true
	return textsurface.New(ed, textsurface.Options{Cols: 30, Rows: 6}) // focused before any frame
}

// BIG/regression: before h6 the first frame started the blink at f.Now, so
// a focused editor's first frame always drew its caret. Now, with a frame
// clock 700 ms ahead (any offset in 530 ms..1060 ms, 1590..2120 ms, ...
// below 15 s), the first frame starts the blink 700 ms in the frame's past:
// no caret in the first frame.
func TestZZRevH6FirstFrameCaretWithAClockSlightlyAhead(t *testing.T) {
	for _, off := range []time.Duration{700 * time.Millisecond, 1800 * time.Millisecond, 5 * time.Second} {
		sf := revh6Editor(t)
		sf.Frame(time.Now().Add(off))
		if !hasCaret(sf.Grid()) {
			t.Errorf("frame clock %v ahead: no caret in the focused editor's first frame", off)
		}
	}
}

// BIG (pre-existing, the class h6 fixed one line of): typing restarts the
// blink on the wall clock; a frame clock some hundreds of ms ahead paints
// the frame right after the keystroke with the caret off.
func TestZZRevH6TypingShowsTheCaretWithAClockAhead(t *testing.T) {
	const off = 700 * time.Millisecond
	sf := revh6Editor(t)
	sf.Frame(time.Now().Add(off))
	for i := 0; i < 3; i++ {
		sf.Type("x")
		sf.Frame(time.Now().Add(off))
		if !hasCaret(sf.Grid()) {
			t.Fatalf("keystroke %d: the frame after it has no caret (frame clock %v ahead)", i, off)
		}
	}
}

// BIG (pre-existing): with a frame clock behind the wall's (the fixed
// clock h6 keeps "as before"), a keystroke starts the blink in the frame
// clock's far future: idle is negative for good, so the 15 s idle stop
// never comes and the editor asks for a timed redraw every 530 ms forever.
func TestZZRevH6BlinkStopsAfterTypingOnAClockBehind(t *testing.T) {
	sf := revh6Editor(t)
	at := time.Unix(1000, 0)
	sf.Frame(at)
	sf.Type("x")
	sf.Frame(at)
	sf.Invalidate()
	sf.Frame(at.Add(20 * time.Second))
	if w := sf.WakeAt(); !w.IsZero() {
		t.Fatalf("20 s after the last keystroke the blink still asks for a redraw at %v (frame clock %v): no idle stop", w, at.Add(20*time.Second))
	}
	if !hasCaret(sf.Grid()) {
		t.Fatalf("20 s after the last keystroke the caret is not solid")
	}
}

// Control: on the wall clock (the real app), the first frame and every
// keystroke show the caret, and the blink stops when idle.
func TestZZRevH6WallClockControl(t *testing.T) {
	sf := revh6Editor(t)
	sf.Frame(time.Now())
	if !hasCaret(sf.Grid()) {
		t.Fatal("first frame: no caret")
	}
	sf.Type("x")
	sf.Frame(time.Now())
	if !hasCaret(sf.Grid()) {
		t.Fatal("after a keystroke: no caret")
	}
	if sf.WakeAt().IsZero() {
		t.Fatal("no blink wake right after a keystroke")
	}
	sf.Invalidate()
	sf.Frame(time.Now().Add(16 * time.Second))
	if !sf.WakeAt().IsZero() || !hasCaret(sf.Grid()) {
		t.Fatal("16 s on: the blink did not stop with the caret solid")
	}
}
