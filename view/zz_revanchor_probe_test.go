package view

import (
	"strings"
	"testing"
)

func hasXYZ(doc *Document) bool { return strings.Contains(doc.Buf.Snapshot().Text().String(), "XYZ") }

// R60a(2): an agent streaming lines directly above the change (each new
// line inserted at the start of the change's line, the way an agent
// writes a block above a function) edits no byte of the change's line;
// the press after the highlight undoes, and the change stays held.
func TestZZRevAnchorStreamRightAbove(t *testing.T) {
	doc, ed, sf, frame, row := holdView(t, false)
	undone := false
	for i := range 60 {
		at := lineAbove(doc, 0)
		rev3Agent(t, doc, at, at, "agent\n")
		frame()
		if i == 0 {
			if r := rowOf(sf.Grid(), "XYZ"); r != row {
				t.Errorf("held change moved from row %d to %d", row, r)
			}
		}
		at = lineAbove(doc, 0)
		rev3Agent(t, doc, at, at, "agent\n")
		sf.Send(cmdZ(false))
		if !hasXYZ(doc) {
			undone = true
			break
		}
	}
	if !undone {
		t.Fatalf("60 presses during a stream right above the change: never undone, a loop (%q)", ed.Message())
	}
}
