package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// R84: a press resolves against the rows as painted, by their stored y, and
// is refused only when the pressed line's own text changed. In markdown a
// line's rows also depend on other lines: an agent opening a fence above a
// wrapped list item changes where its rows hang (Pre), though its text is
// the same. In a code file (control: the same steps on a .txt pass) the
// rows stay as painted.

// The click lands on other bytes than were under the pointer.
func TestZZRev83ClickOnRowRewrappedByAFenceAbove(t *testing.T) {
	src := "intro\n\n- " + strings.Repeat("abcdefg ", 60) + "\n"
	x := mdHarness(t, src)
	x.frame()
	if x.ed.ln(2).rows() < 4 {
		t.Fatalf("the list item takes %d rows", x.ed.ln(2).rows())
	}
	p := port.Point{X: x.ed.textX() + 30*testCW + 1, Y: x.ed.rowTop(2, 3) + 10}
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	x.release()
	want, _ := x.ed.Selection()
	x.goTo(0)
	x.frame() // the person sees this frame: the byte under p is want
	if _, err := x.ed.AgentReplace(0, 0, "```\n"); err != nil {
		t.Fatal(err)
	}
	to, ok := x.ed.Aim(p)
	if !ok {
		t.Fatalf("press refused though the clicked line's text did not change")
	}
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: to, Clicks: 1})
	x.release()
	if got, _ := x.ed.Selection(); got != want+4 {
		t.Errorf("click on painted byte %d (%q) put the caret at %d (%q), want %d", want, src[want:want+6], got-4, x.text()[got:got+6], want+4)
	}
}
