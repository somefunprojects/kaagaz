package view

import (
	"strings"
	"testing"
)

// Breaks Sentence 4.
// In a narrow unwrapped pane where textW is 3 columns (10 cols total, 7-col
// gutter), cannotShow returns false (3 - 1 >= 1). When the change starts at a
// 4-cell tab preceded by a 4-cell tab, neither tab fits inside textW so
// seenBytes records no span at the change's column; placeSeen is always false
// while cannotShow is also false. Pressing cmd-Z repeatedly gets permanently
// stuck.
func TestZZNeonAnchorS4NarrowUnwrappedTabLoops(t *testing.T) {
	doc, ed, sf, frame := fableView(t, rev3Lines(100), false, true, 10, 10)
	at := doc.Buf.Snapshot().Text().LineStart(50)
	rev3Agent(t, doc, at, at, "\t")
	frame()
	ed.SelectRange(sf, at+1, at+1)
	sf.Type("\tXYZ")
	frame()
	ed.SelectRange(sf, 0, 0)
	frame()

	for range 10 {
		sf.Send(cmdZ(false))
		frame()
		frame()
		if !strings.Contains(doc.Buf.Snapshot().Text().String(), "\t\tXYZ") {
			return
		}
	}
	t.Fatalf("Sentence 4 broken: 10 cmd-Z presses stuck on a tab change in a 10-col unwrapped pane (%q)", ed.Message())
}
