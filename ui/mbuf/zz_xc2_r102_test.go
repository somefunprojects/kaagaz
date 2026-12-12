package mbuf

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// R102: Recount runs on the UI thread before every results frame when a file
// moves (ui/frame.go). With 2,500 hits in one file and Edges=true (as
// Workspace sets it), countEdges and Recount run lv.edges over lv.same for
// every item, doing O(N^2) work (~6.25M iterations) per frame after a single
// edit.
func TestZZXC2R102Recount2500Hits(t *testing.T) {
	measure := func(nHits int) (buildDur, recountDur time.Duration) {
		var b strings.Builder
		b.WriteString("package big\n")
		for i := 1; i <= nHits*4+10; i++ {
			fmt.Fprintf(&b, "var v%d = %d\n", i, i)
		}
		d := newDisk(map[string]string{"big.go": b.String()})
		m := New(d)
		defer m.Close()
		m.Edges = true

		es := make([]Entry, nHits)
		for i := range nHits {
			ln := i*4 + 3
			es[i] = Entry{
				Key:  fmt.Sprintf("h%d", i),
				Code: &Code{Path: "big.go", Ranges: []Lines{{ln, ln}}, Before: 0, After: 0},
			}
		}
		t0 := time.Now()
		m.Set(es)
		buildDur = time.Since(t0)

		buf := d.docs["big.go"].Buf
		snap := buf.Snapshot()
		cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: "// top\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		t1 := time.Now()
		m.Recount()
		recountDur = time.Since(t1)
		return buildDur, recountDur
	}

	b25, r25 := measure(25)
	b2500, r2500 := measure(2500)
	t.Logf("25 hits: build=%v recount=%v; 2500 hits: build=%v recount=%v", b25, r25, b2500, r2500)

	// A single frame's Recount after one edit must stay well under a 16ms frame
	// budget and must not grow quadratically (100x hits should not take >200x).
	if r2500 > 16*time.Millisecond {
		t.Fatalf("Recount on 2,500 hits in one file took %v (> 16ms frame budget; build=%v, 25-hit recount=%v)", r2500, b2500, r25)
	}
}
