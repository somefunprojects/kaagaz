package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Review and a file share one side; commenting from the review opens the
// comment box in the file (hiding the review, so listSide() == noSide), and
// closing the box with esc (or submitting with cmd-enter) runs closeComposer,
// which sets w.focus = paneRight without calling roles() because syncFocus
// finds roleSide(paneRight) == noSide. w.focus (1/list) then disagrees with
// focusedRole() (0/file) even after settle and frames.
func TestZZRevRoles1CloseComposerOneSide(t *testing.T) {
	for _, how := range []string{"esc", "cmd-enter"} {
		t.Run(how, func(t *testing.T) {
			r := newR801(t)
			w := r.w
			r.s.sidesOff = true

			// Move the review into the first side so file and review share one side.
			r.s.key("cmd-alt-R")
			r.s.key("ctrl-cmd-left")
			r.frames()
			wantKinds(t, w, "review")
			agree(t, w, "review alone in one side")

			// Click a code line in the review and open a comment box from it.
			r.press(r.caretPoint(), 1)
			r.frames()
			if w.held() {
				t.Fatalf("setup: press on code line left keys held (%q)", w.Message())
			}
			r.cmdK()
			r.frames()
			if w.comp == nil {
				t.Fatalf("setup: no comment box opened (%q)", w.Message())
			}
			wantKinds(t, w, "file")
			agree(t, w, "comment box open")

			if how == "cmd-enter" {
				r.s.driver().Type("note")
				r.s.key("cmd-enter")
			} else {
				r.s.key("esc")
			}
			r.s.settle()
			agree(t, w, how+" closing comment box opened from review in same side, settled")
		})
	}
}

// Closing the review tab does not relayout; until the next frame, w.lay.review
// still holds the old non-empty rect. A pointer press inside that stale rect
// before the next frame sets w.capture = paneRight while listSide() == noSide.
func TestZZRevRoles1PointerCaptureBetweenFrames(t *testing.T) {
	w, s, _ := newSearch(t)
	s.sidesOff = true
	s.settle()
	wantKinds(t, w, "file|review")

	revRect := w.reviewRect()
	if !visible(revRect) {
		t.Fatal("setup: review rect not visible")
	}
	pt := port.Point{
		X: (revRect.Min.X + revRect.Max.X) / 2,
		Y: (revRect.Min.Y + revRect.Max.Y) / 2,
	}

	// Close the review without running a frame in between.
	s.key("cmd-alt-R")
	s.key("cmd-W")
	wantKinds(t, w, "file")
	if w.listSide() != noSide {
		t.Fatalf("setup: listSide = %v, want none", sideName(w.listSide()))
	}

	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: pt})
	agree(t, w, "pointer press in stale review rect between frames")
}
