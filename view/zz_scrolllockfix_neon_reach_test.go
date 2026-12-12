package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// BIG: List.scrollTo calls l.reach(it, h) unconditionally on every downward
// scroll step (even 1px at line 0), probing ed.setInner(h - 1). That calls
// ed.setScrollU -> e.ln(lastLine) on the item's off-screen last line,
// synchronously scanning an off-screen >longLineBytes line on the UI thread
// (violating listwrap.go's off-screen long-line guard / R102), and with Wrap
// on also wrapping it and jumping the item's height.
func TestZZScrollLockFixNeonReachScansOffscreenLongLastLine(t *testing.T) {
	for _, wrap := range []bool{false, true} {
		t.Run(fmt.Sprintf("wrap=%v", wrap), func(t *testing.T) {
			var b strings.Builder
			for i := range 200 {
				fmt.Fprintf(&b, "line %d\n", i)
			}
			b.WriteString(strings.Repeat("x", 100_000)) // 100KB last line, 200 lines off-screen
			doc := newDoc(t, b.String())
			doc2 := newDoc(t, lines(20, "below"))
			src := &listSrc{snap: &listSnap{items: []Item{
				docTo(2, doc, "a.go", 0, -1),
				headItem(3, HeadFile, HeadCell{Role: CellPath, Text: "b.go"}),
				docTo(4, doc2, "b.go", 0, -1),
			}}}
			l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
			l.Wrap = wrap
			t.Cleanup(l.Close)
			x := &listHarness{t: t, l: l, src: src, h: &nopHost{}, now: time.Unix(1000, 0), W: 600, H: 200}
			x.frame()
			if x.l.anchorID != 2 {
				t.Fatalf("premise: anchorID=%d want 2", x.l.anchorID)
			}
			ed := x.l.eds[2].ed
			scannedBefore := ed.scanned
			x.wheel(1)
			if ed.scanned > scannedBefore {
				t.Fatalf("1px downward wheel at line 0 scanned %d bytes of off-screen last line (longs=%d)",
					ed.scanned-scannedBefore, len(ed.long))
			}
		})
	}
}
