package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// BIG: RevealBox (showBox) ignores blocks with tb.Hidden and never opens the
// enclosing fold, violating note 24 rule 4 ("revealing it opens the fold").
func TestZZCF_RevealBoxOpensFold(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.ed.Boxes = func(snap *buffer.Snapshot, width float32) []Box {
		return []Box{{Key: "c1", At: snap.Text().LineStart(lnF + 5), Height: 60}}
	}
	x.frame()
	if _, ok := x.ed.BoxRect("c1"); !ok {
		t.Fatal("premise: box c1 not painted before fold")
	}
	x.ed.FoldAll()
	x.frame()
	if _, ok := x.ed.BoxRect("c1"); ok {
		t.Fatal("hidden box was still painted")
	}
	x.ed.RevealBox("c1")
	x.frame()
	if x.ed.Folded(lnF) != 0 {
		t.Errorf("RevealBox on a box inside folded F did not open F (Folded=%d)", x.ed.Folded(lnF))
	}
	if _, ok := x.ed.BoxRect("c1"); !ok {
		t.Errorf("RevealBox on a box inside folded F did not make box visible")
	}
}
