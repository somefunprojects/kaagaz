package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Promise 5, "never slow", for a file under the 8 MB cut: the person reads
// a function near the end of a ~4 MB Go file (the band shown) while an
// agent edits near its top (imports, a line at a time). Each revision's
// first changed byte is near the start, so the memo re-parses from there
// down to the view: every frame pays for the whole file (~20 ms/MB). A
// frame must stay within a frame budget (16 ms at p50).
func TestRevStickyAgentEditsAboveBigFile(t *testing.T) {
	loadbudget.Watch(t)
	src := goSource(4 << 20)
	x := newHarness(t, src)
	x.doc.Path = "big.go"
	x.ed.Sticky = true
	off := strings.LastIndex(src, "\treturn x") - 200
	x.setSel(0, selection.Caret(off))
	x.frame()
	x.do("cursor.lineUp")
	x.frame()
	// manager ruling: over 96 KB the parse runs off the frame; wait for it (bounded)
	waitBand := func() bool {
		for end := time.Now().Add(10 * time.Second); !x.ed.band.ok && time.Now().Before(end); {
			time.Sleep(5 * time.Millisecond)
			x.frame()
		}
		return x.ed.band.ok
	}
	if !waitBand() {
		t.Fatal("no band near the end")
	}
	at := strings.Index(src, "import")
	var ds []time.Duration
	for i := range 20 {
		t0 := time.Now()
		if i%2 == 0 {
			x.ed.AgentReplace(at, at, "// x\n")
		} else {
			x.ed.AgentReplace(at, at+5, "")
		}
		x.frame()
		ds = append(ds, time.Since(t0))
	}
	if !waitBand() {
		t.Fatal("band gone")
	}
	slices.Sort(ds)
	if med := ds[len(ds)/2]; med > loadbudget.Budget(16*time.Millisecond) {
		t.Fatalf("agent edit above + frame on a %d-byte Go file, band shown: median %v, max %v (budget 16 ms)", len(src), med, ds[len(ds)-1])
	}
}
