package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer (r94). "Any key ... counts; a key release does not." A
// modifier going down alone is a Stroke with Key == KeyNone (ui heard and
// heldKeyEvent name it: "a modifier alone"). undoAct counts it as the person
// doing something, so whoever lets go of cmd between the two presses gets
// "changed since shown" on the second: in a host that tells modifiers,
// sentence 1 is false for them. (Today's Gio backend drops such keys.)
func TestZZFableR94ModifierAloneIsNoAction(t *testing.T) {
	doc, ed, sf, frame := r94Pending(t)
	sf.Send(port.KeyRelease{Key: port.KeyNone})
	sf.Send(port.Stroke{Key: port.KeyNone, Mods: port.ModCmd}) // cmd down again, before Z
	frame()
	sf.Send(cmdZ(false))
	if hasXYZ(doc) {
		t.Fatalf("cmd let go and pressed again between the two presses counted as an action (%q)", ed.Message())
	}
}
