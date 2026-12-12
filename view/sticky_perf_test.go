package view

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// stickyOn turns the sticky header on for a test editor (sticky.go).
var stickyOn = func(x *harness) {}

// goSource is a Go file of about n bytes: functions with bodies of varied
// length, a type with a struct body, methods, doc comments.
func goSource(n int) string {
	var b strings.Builder
	b.WriteString("package big\n\nimport \"fmt\"\n\n")
	for i := 0; b.Len() < n; i++ {
		fmt.Fprintf(&b, "// T%d is a type.\ntype T%d struct {\n\tA int\n\tB string\n}\n\n", i, i)
		fmt.Fprintf(&b, "// F%d does things.\nfunc (t *T%d) F%d(x int) (int, error) {\n", i, i, i)
		for j := range 5 + i%30 {
			fmt.Fprintf(&b, "\tif x > %d {\n\t\tfmt.Println(\"value\", x, t.A, %q)\n\t}\n", j, "s")
		}
		b.WriteString("\treturn x, nil\n}\n\n")
	}
	return b.String()
}

// Keystroke plus frame on Go files of ~50 KB, ~1 MB and ~4 MB, the caret in
// a function's body far down the file (the band shown): a space typed and
// deleted at the caret (still Go), a word typed at the caret (not Go until
// it is done: the band waits for a parse off the frame), and an agent's
// line inserted and removed near the top. "absent" counts frames right
// after an edit with no band; "later" those still without one after 60 ms
// (the parse off the frame done; a person typing fast).
//
//	STICKY_PERF=1 go test -run TestStickyKeystrokeCost -v ./view
//	STICKY_PERF=1 STICKY_OFF=1 ... (the same, no band: the cost before)
func TestStickyKeystrokeCost(t *testing.T) {
	if os.Getenv("STICKY_PERF") == "" {
		t.Skip("STICKY_PERF=1 to measure")
	}
	for _, size := range []int{40 << 10, 60 << 10, 1 << 20, 4 << 20} {
		src := goSource(size)
		x := newHarness(t, src)
		x.doc.Path = "big.go"
		wake := make(chan struct{}, 1)
		x.ed.SetWake(func() {
			select {
			case wake <- struct{}{}:
			default:
			}
		})
		if os.Getenv("STICKY_OFF") == "" {
			stickyOn(x)
		}
		off := strings.Index(src[len(src)*3/4:], "\treturn x") + len(src)*3/4
		x.setSel(0, selection.Caret(off))
		x.frame()
		x.do("cursor.lineUp")
		x.do("cursor.lineUp")
		x.do("cursor.lineStart")
		t0 := time.Now()
		x.frame() // the first with the top row in a declaration: the first parse
		firstFrame := time.Since(t0)
		for !x.ed.band.ok && time.Since(t0) < 5*time.Second { // a big text: parsed off the frame
			select {
			case <-wake:
			case <-time.After(20 * time.Millisecond):
			}
			x.frame()
		}
		first := time.Since(t0)
		top := strings.Index(src, "import")
		for _, sc := range []struct {
			name string
			edit func(i int)
		}{
			{"space at the caret", func(i int) {
				if i%2 == 0 {
					x.doArgs("edit.insert", Args{Text: " "})
				} else {
					x.do("delete.charLeft")
				}
			}},
			{"f(a) typed at the caret", func(i int) { // not Go while the call is open
				if i%8 < 4 {
					x.doArgs("edit.insert", Args{Text: "f(a)"[i%8 : i%8+1]})
				} else {
					x.do("delete.charLeft")
				}
			}},
			{"agent line at the top", func(i int) {
				if i%2 == 0 {
					x.ed.AgentReplace(top, top, "// x\n")
				} else {
					x.ed.AgentReplace(top, top+5, "")
				}
			}},
		} {
			var ds, backs []time.Duration
			absent, later := 0, 0
			for i := range 200 {
				t0 := time.Now()
				sc.edit(i)
				x.frame()
				ds = append(ds, time.Since(t0))
				if !x.ed.band.ok {
					absent++
					if i%20 == 0 { // now and then, a pause: how long until the band is back
						t1 := time.Now()
						for !x.ed.band.ok && time.Since(t1) < 500*time.Millisecond {
							select {
							case <-wake:
							case <-time.After(20 * time.Millisecond):
							}
							x.frame()
						}
						if x.ed.band.ok {
							backs = append(backs, time.Since(t1))
						} else {
							later++
						}
					}
				}
			}
			slices.Sort(ds)
			slices.Sort(backs)
			back := time.Duration(0)
			if len(backs) > 0 {
				back = backs[len(backs)/2]
			}
			t.Logf("%8d bytes, %-22s band %v: edit+frame median %v p99 %v max %v; no band right after %d of 200, back after a pause in %v (median), not back in 500 ms %d; first band %v (first frame %v)",
				len(src), sc.name, x.ed.Sticky, ds[len(ds)/2], ds[len(ds)*99/100], ds[len(ds)-1], absent, back, later, first, firstFrame)
		}
	}
}
