package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// rev3-dead-e: one move line (a key press; held, it repeats) in a file with
// 3 000 comment markers whose stamps are 1 023 entries behind (just short of
// a re-stamp) stays under a frame (16 ms), with one cursor and with eight
// cursors on separate lines. On d04aab8d (marker trees) it costs well under
// 1 ms; commentIn asks QueryMarkers once per moved block, and each ask maps
// every marker through every pending entry.
func TestZZDeadE3RMoveLineCostWithManyComments(t *testing.T) {
	loadbudget.Watch(t)
	for _, carets := range []int{1, 8} {
		x := lineHarness(t, "", strings.Repeat("line of text\n", 4000)+"|")
		for i := range 3000 {
			s := 13 * (1000 + i)
			if _, err := x.doc.Buf.AddMarker(marker.Spec{Start: s, End: s + 4, Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse}); err != nil {
				t.Fatal(err)
			}
		}
		for i := range 1023 {
			s := x.doc.Buf.Snapshot()
			at := s.Text().Len() - (i % 500)
			cs, err := change.New(s.Text().Len(), change.Replace{Start: at, End: at, Text: "x"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := x.doc.Buf.Apply(buffer.Tx{Base: s.Rev(), Changes: cs}); err != nil {
				t.Fatal(err)
			}
		}
		x.frame()
		var rs []selection.Range
		for k := range carets {
			rs = append(rs, selection.Caret(13*(10+3*k)))
		}
		x.setSel(0, rs...)
		t0 := time.Now()
		x.ed.Exec(x.host, "edit.moveLineDown", Args{})
		d := time.Since(t0)
		if u, _ := x.doc.Hist.Groups(Human); len(u) == 0 {
			t.Fatalf("%d carets: not moved (msg %q)", carets, x.ed.msg)
		}
		t.Logf("%d carets: move line took %v", carets, d)
		if d > loadbudget.Budget(16*time.Millisecond) {
			t.Errorf("%d carets: one move line took %v with 3000 comments 1023 entries behind (a frame is 16ms; d04aab8d: under 1ms)", carets, d)
		}
	}
}
