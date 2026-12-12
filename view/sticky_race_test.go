package view

import (
	"fmt"
	"github.com/somefunprojects/kaagaz/text/selection"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/godecl"
)

// oracleBand is the line the band must pin now (a fresh whole parse of the
// text), or -1.
func (x *harness) oracleBand() int {
	e := x.ed
	hs, y := e.heights(), e.scrollYU()
	top, _ := hs.RowAt(y)
	if d, ok := godecl.Enclosing(godecl.Parse([]byte(e.Text())), top); ok && d.Line < top {
		return d.Line
	}
	return -1
}

var raceEdits = []string{"", " ", "\n", "x", "(", ")", "{", "}", "`", "\"", "'", "/*", "*/", "// c\n", "\nfunc H() {\n}\n", "\ntype U int\n", "//line a.y:7\n"}

// Edits by the person and by an agent, anywhere, while the view sits in a
// declaration; whole parses run off the frame (SyncBytes lowered) and land
// whenever they land. After every frame the band is the one a fresh parse
// gives, or absent; once the parse lands it is there.
func TestStickyNeverWrongUnderRaces(t *testing.T) {
	defer func(n int) { godecl.SyncBytes = n }(godecl.SyncBytes)
	before := runtime.NumGoroutine()
	for seed := range 12 {
		godecl.SyncBytes = []int{64, 300, 2000, 96 << 10}[seed%4]
		r := rand.New(rand.NewPCG(uint64(seed), 5))
		var b strings.Builder
		b.WriteString("package p\n\nimport \"fmt\"\n\n")
		for i := range 12 {
			fmt.Fprintf(&b, "// F%d does.\nfunc F%d(a int) {\n", i, i)
			for j := range 3 + r.IntN(25) {
				fmt.Fprintf(&b, "\tfmt.Println(a, %d, \"s %d\", 'c')\n", j, i)
			}
			b.WriteString("}\n\ntype T" + fmt.Sprint(i) + " struct {\n\tA int\n}\n\n")
		}
		x := newHarness(t, b.String())
		x.doc.Path = "p.go"
		x.ed.Sticky = true
		wake := make(chan struct{}, 1)
		x.ed.SetWake(func() {
			select {
			case wake <- struct{}{}:
			default:
			}
		})
		x.frame()
		for step := range 120 {
			n := x.ed.text.Len()
			a := r.IntN(n + 1)
			z := min(n, a+r.IntN(3)*r.IntN(6))
			ins := raceEdits[r.IntN(len(raceEdits))]
			if r.IntN(2) == 0 {
				x.ed.AgentReplace(a, z, ins)
			} else {
				x.ed.ReplaceText(a, z, ins)
			}
			if r.IntN(3) == 0 {
				lines := x.ed.text.LineCount()
				x.top(r.IntN(lines), float32(r.IntN(30)))
			}
			x.frame()
			got := -1
			if x.ed.band.ok {
				got = x.ed.band.line
			}
			if want := x.oracleBand(); got >= 0 && got != want {
				t.Fatalf("seed %d step %d: band on line %d, a fresh parse says %d", seed, step, got, want)
			}
			if r.IntN(4) == 0 { // a pause: the parse elsewhere lands
				select {
				case <-wake:
				case <-time.After(40 * time.Millisecond):
				}
				x.frame()
				got = -1
				if x.ed.band.ok {
					got = x.ed.band.line
				}
				if want := x.oracleBand(); got != want {
					// one more frame: a parse that landed may have been of an older revision
					x.frame()
					select {
					case <-wake:
					case <-time.After(40 * time.Millisecond):
					}
					x.frame()
					got = -1
					if x.ed.band.ok {
						got = x.ed.band.line
					}
					if got != want {
						t.Fatalf("seed %d step %d: after the parse landed the band is on line %d, a fresh parse says %d", seed, step, got, want)
					}
				}
			}
		}
		x.doc.Close() // a parse may be under way: it ends, and nothing is kept
	}
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before+2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before+2 {
		t.Fatalf("%d goroutines, %d before: a parse did not end", n, before)
	}
}

// Every kind of reveal, made in the frame after an edit (the parse of that
// revision still under way, no band known): once it lands, the target is
// not under the band.
func TestStickyRevealsWithParsePending(t *testing.T) {
	for _, kind := range []string{"Jump", "RevealOffset", "SelectRange", "RevealBelow", "lineUp", "typing", "RevealBox"} {
		t.Run(kind, func(t *testing.T) {
			x, settle := rev2Async(t)
			line := lnF + 12 // the covered row's line
			off := x.ed.text.LineStart(line)
			if kind == "RevealBox" {
				setBoxes(x, nil, testBox{"c", line, 60})
				x.frame()
				x.top(line+3, 0)
				settle()
			}
			end := x.ed.text.Len()
			x.ed.AgentReplace(end, end, "// agent\n") // a new revision: its parse pending
			switch kind {
			case "Jump":
				x.ed.Jump(x.host, off, off)
			case "RevealOffset":
				x.ed.RevealOffset(x.host, off)
			case "SelectRange":
				x.ed.SelectRange(x.host, off, off)
			case "RevealBelow":
				x.setSel(0, selection.Caret(off))
				x.ed.RevealBelow(x.host, 2)
			case "lineUp":
				x.setSel(0, selection.Caret(x.ed.text.LineStart(line+1)))
				x.do("cursor.lineUp")
			case "typing":
				x.setSel(0, selection.Caret(off))
				x.typ(" ")
			case "RevealBox":
				x.ed.RevealBox("c")
			}
			settle()
			target := off
			if kind == "RevealBox" || kind == "RevealOffset" {
				target = x.ed.text.LineStart(line)
			} else {
				target = x.ed.sel.Main().Head
			}
			if !x.ed.band.ok {
				t.Fatalf("%s: no band after the parse landed (top line %d): the check would be empty", kind, x.ed.TopLine())
			}
			if top, _, _, _ := x.ed.RowInView(target); top < x.ed.bandBottom()-0.5 {
				t.Fatalf("%s: the target's row is at %v, under the band (to %v)", kind, top, x.ed.bandBottom())
			}
		})
	}
}

// In a file that is not Go nothing is reserved: a jump to the top row, in
// view, scrolls nothing.
func TestStickyNoReserveOffGo(t *testing.T) {
	x := newHarness(t, stickySrc())
	x.doc.Path, x.ed.Sticky = "p.txt", true
	x.top(lnF+12, 0)
	y := x.ed.ScrollY()
	off := x.ed.text.LineStart(lnF + 12)
	x.ed.Jump(x.host, off, off)
	x.frame()
	if x.ed.ScrollY() != y {
		t.Fatalf("a jump to the top row of a .txt file scrolled from %v to %v", y, x.ed.ScrollY())
	}
}

// A click on the top row of a Go file where no band shows (between
// declarations) puts the caret there and scrolls nothing: a click's reveal
// reserves no row.
func TestStickyClickOnTopRowScrollsNothing(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.top(lnF+42, 0) // the blank line after F: no band
	if x.ed.band.ok {
		t.Fatal("a band between declarations")
	}
	y := x.ed.ScrollY()
	x.click(lnF+42, 0, 1, 0)
	x.frame()
	if x.ed.ScrollY() != y {
		t.Fatalf("a click on the top row scrolled from %v to %v", y, x.ed.ScrollY())
	}
}
