package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// Reviewer (rev-undo3). R52(4) meets R52's promise: a group spanning a.go
// and b.go, a.go's part in sight in a.go's file view, b.go shown nowhere.
// One press undoes b.go's part too, text no frame ever showed. R52 does
// not say what the press should do (go to b.go first? refuse?): needs a
// ruling; this test holds the promise as written.
func TestZZRevUndo3LinkedGroupOtherFileOutOfSight(t *testing.T) {
	a, ed, sf, frame := rev3View(t, "a\n", false)
	b := NewDocument("b\n", buffer.Options{})
	b.Path = "b.go"
	t.Cleanup(b.Close)
	sf.Type("A1 ")
	frame()
	snap := b.Buf.Snapshot()
	cs, _ := change.New(snap.Text().Len(), change.Replace{Text: "B1 "})
	if _, err := b.Buf.Apply(buffer.Tx{Actor: Human, Group: buffer.GroupNew, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if rowOf(sf.Grid(), "A1 a") < 0 {
		t.Fatalf("setup: A1 not in view:\n%s", sf.Dump())
	}
	sf.Send(cmdZ(false))
	frame()
	if !strings.Contains(b.Buf.Snapshot().Text().String(), "B1") {
		t.Fatalf("one press in a.go undid b.go's part of the group, which no view showed (a %q, msg %q)", a.Buf.Snapshot().Text().String(), ed.Message())
	}
}
