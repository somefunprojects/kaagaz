package view

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// tf-cols' TestZZRevColsFromLineLaidOutMidFrame (rev-tf-cols fa13330a), as
// far as this branch has the API (no PersonSelected): a frame never asks
// the selection start's x unless it is a jump's, so an off-screen start
// line changed by an agent is not laid out mid-paint and the painted record
// stays (R84, R60a).
func TestReplaceFromLineNotLaidOutMidFrame(t *testing.T) {
	var b strings.Builder
	for i := range 400 {
		fmt.Fprintf(&b, "line %d %s\n", i, strings.Repeat("word ", 30))
	}
	x := newWrapHarness(t, b.String(), 300, 20*21+statusH)
	e := x.ed
	e.SelectRange(x.host, 0, len(b.String()))
	e.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 21 * 600}})
	x.harness.frame()
	e.unsettled = 0
	for range 10 {
		snap := x.doc.Buf.Snapshot()
		cs, err := change.New(snap.Text().Len(), change.Replace{Text: "agent words grow line zero "})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := x.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		x.harness.frame()
	}
	if e.unsettled != 0 || e.aimSnap == nil {
		t.Fatalf("%d frames laid a row out mid-paint and dropped the painted record", e.unsettled)
	}
}
