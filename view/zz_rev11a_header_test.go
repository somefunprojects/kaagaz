package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// rev11a: the file's name is the header's first priority (LayoutHeader's
// doc: "the file's name at MinName runes, then the counters"), but when no
// counter fits the "+N" is placed without checking its room, so it takes
// the name's: a narrow header shows "+1" and a cut name ("fra…go") where
// the whole name and no counter would fit.
func TestZZRev11aPlusNCutsTheName(t *testing.T) {
	th := Theme{}.Resolve()
	h := HeaderSpec{Help: true, Name: "frame.go", Counters: []Counter{{Text: "4 to review", Dot: port.Color(0xffaa00ff)}}}
	// room for the cap and the whole name (8 runes, 64 px), not for "+1"
	sp := th.Space
	w := sp.Side + max(sp.KeyCap, 7+sp.Pad) + sp.HeaderGap + 64 + sp.HeaderGap + 14 + sp.Side - 1
	l := LayoutHeader(&th, w, h, mono)
	if l.Name.Text != "frame.go" {
		t.Errorf("at %v px the name is %q (counters %+v): a \"+N\" took the name's room", w, l.Name.Text, l.Counters)
	}
	for _, c := range l.Counters {
		if c.X < l.Name.X+l.Name.W {
			t.Errorf("counter %q at %v overlaps the name ending at %v", c.Text, c.X, l.Name.X+l.Name.W)
		}
	}
}
