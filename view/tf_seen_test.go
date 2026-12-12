package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Fix round 1 (R90, front): what counts as seen is the bytes each row
// held when painted. A restyle or rewrap since (a font change, wrap turned
// off, a narrower view not yet painted) never widens it.
func TestTFSeenRestyleNeverWidensSeen(t *testing.T) {
	line := strings.Repeat("word ", 380) + "TAIL" // about 20 rows wrapped: its tail below the view
	text := "top\n" + line + "\nnext\n"
	tail := strings.Index(text, "TAIL")
	for _, c := range []struct {
		name string
		do   func(x *harness)
	}{
		{"font size up", func(x *harness) { x.ed.Font.Size = 8 }},
		{"wrap off", func(x *harness) { x.ed.Wrap = false }},
		{"nothing", func(x *harness) {}},
	} {
		x := newHarness(t, text)
		x.ed.Wrap = true
		x.frame()
		x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 0}})
		c.do(x)
		x.ed.Jump(x.host, tail, tail+4)
		x.ed.TextView()
		_, pls := x.ed.PaintedRows()
		painted := false
		for _, pl := range pls {
			if pl.Line == 1 && pl.SeenTo >= tail+4-x.ed.text.LineStart(1) {
				painted = true
			}
		}
		if painted {
			t.Fatalf("%s: setup: the tail was painted", c.name)
		}
		if got := x.ed.SeenAsIs(tail, tail+4, true) || x.ed.SeenRange(tail, tail+4); got != painted {
			t.Errorf("%s: seen %v, painted %v", c.name, got, painted)
		}
	}
}
