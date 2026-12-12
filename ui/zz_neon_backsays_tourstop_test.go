package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// SMALL: clicking the tour's title row puts the list OffText (tourStopIn is -1,
// comment opens a whole-tour comment, and resultsWhere's own doc says "none:
// the title or a paragraph"), yet list.Focused() still holds stop 1's code item
// so nav.back claims ", stop 1 of 3".
func TestZZNeonBackSaysTourOffTextClaimsStop(t *testing.T) {
	x, p := tourReady(t)
	w, h := x.l.W, x.s.h
	if got := stopAt(p); got != 0 {
		t.Fatalf("premise: start at stop %d, want 0", got)
	}
	// Click the tour's title row at the top of its body.
	body := w.bodyOf(w.whereIs(w.resultsTab(p)))
	pt := port.Point{X: body.Min.X + 40, Y: body.Min.Y + 6}
	w.Event(h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Clicks: 1, Pos: pt})
	w.Event(h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: pt})
	x.s.settle()
	if !p.list.OffText || p.tourStopIn() != -1 {
		t.Fatalf("premise: clicking tour title did not set OffText (offText=%v tourStopIn=%d)", p.list.OffText, p.tourStopIn())
	}
	// Switch to a file tab, then back to the tour.
	w.switchTo(h, paneLeft, w.fileTab(w.cur))
	x.s.settle()
	if w.Focus() != "file" {
		t.Fatalf("premise: focus=%q, want file", w.Focus())
	}
	w.Run(h, CmdNavBack)
	x.s.settle()
	if p.tourStopIn() != -1 {
		t.Fatalf("premise: after back, expected OffText (tourStopIn=-1), got %d", p.tourStopIn())
	}
	want := "back to tour: How c reaches d"
	if got := w.Message(); got != want {
		t.Fatalf("caret is off text on title/paragraph (tourStopIn=-1), yet strip claimed a stop: %q, want %q", got, want)
	}
}
