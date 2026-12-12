package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// Reviewer (rev-undo4). R60 N2 "the next press (checked again) undoes".
// One group of two small edits, far apart sideways, in a view that does
// not wrap (the file pane's default): a multi-cursor rename of "foo" at
// column 4 of one line and column 115 of the next (a split pane is ~80
// columns), or two carets on one long line. fits looks at each edit's own
// width only, so it says the change fits and every byte must be painted
// whole; no sideways scroll shows both columns at once, and the first-byte
// rule does not apply to a change that "fits". Every press goes to it
// again: the undo is never made.
func TestZZRevUndo4SidewaysSpreadNeverUndone(t *testing.T) {
	for _, c := range []struct {
		name string
		text string
		at   func(string) [2]int
	}{
		{"two lines", "    foo := 1\n" + strings.Repeat("x", 110) + " foo()\nnext\n", func(s string) [2]int {
			return [2]int{4, strings.LastIndex(s, "foo")}
		}},
		{"one long line", strings.Repeat("abcdefghij", 60) + "\nnext\n", func(string) [2]int { return [2]int{5, 550} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc, ed, sf, frame := rev3View(t, c.text, false)
			snap := doc.Buf.Snapshot()
			at := c.at(c.text)
			cs, err := change.New(snap.Text().Len(),
				change.Replace{Start: at[0], End: at[0] + 3, Text: "bar"},
				change.Replace{Start: at[1], End: at[1] + 3, Text: "bar"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := doc.Buf.Apply(buffer.Tx{Actor: Human, Group: buffer.GroupNew, Base: snap.Rev(), Changes: cs}); err != nil {
				t.Fatal(err)
			}
			frame()
			for press := 1; press <= 4; press++ {
				sf.Send(cmdZ(false))
				frame()
				if doc.Buf.Snapshot().Text().String() == c.text {
					return
				}
				if !ed.UndoPending() {
					t.Fatalf("press %d neither undid nor went to the change (msg %q)", press, ed.Message())
				}
			}
			t.Fatalf("four presses did not undo a two-caret edit far apart sideways (msg %q):\n%s", ed.Message(), sf.Dump())
		})
	}
}
