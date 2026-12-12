package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// Finding 2: aimAt (view/painted.go) finds a painted row's end column from the
// next entry in e.aimRows. For the last painted row of a partially-visible
// wrapped line (whose later rows were below the viewport and not in aimRows),
// end falls back to l.n (the end of the whole line). Clicking in the trailing
// blank space of that row after an agent opens a fence above hits bytes from
// the off-screen row below (which the fence pulled into the viewport).
func TestZZNeonMdAimClicksOffscreenBytesOnPartialLine(t *testing.T) {
	// Row 2 ends early before a long word that wraps onto row 3 (off-screen).
	line := "> > > - [x] " + strings.Repeat("aa ", 12) + "OFFSCREEN_LONG_WORD_12345"
	src := "intro\n\n" + line + "\n"
	x := mdHarness(t, src)
	sz := port.Point{X: 300, Y: 5*21 + statusH}
	neonFrameAt(x, sz)

	_, painted := x.ed.PaintedRows()
	var pl PaintedLine
	for _, p := range painted {
		if p.Line == 2 {
			pl = p
		}
	}
	if pl.Rows <= pl.R1+1 {
		t.Fatalf("setup: expected off-screen rows below R1=%d (total Rows=%d)", pl.R1, pl.Rows)
	}
	lastPaintedRow := pl.R1
	// Click inside the text area, in the trailing blank space of lastPaintedRow
	// (left of the scrollbar lane), before the edit: lands at end of lastPaintedRow.
	p := port.Point{X: x.ed.textX() + x.ed.wrapW - 4, Y: x.ed.rowTop(2, lastPaintedRow) + x.ed.lineH/2}
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	x.release()
	want, _ := x.ed.Selection()
	offIdx := strings.Index(src, "OFFSCREEN_LONG_WORD")
	if want <= x.ed.text.LineStart(2) || want > offIdx {
		t.Fatalf("setup: pre-edit click at %v landed at %d (lineStart=%d, offscreen=%d)", p, want, x.ed.text.LineStart(2), offIdx)
	}

	x.goTo(0)
	neonFrameAt(x, sz) // person sees this frame: row lastPaintedRow ends before offIdx
	// Agent turns line 0 ("intro") into a fence opener ("```"): same line count,
	// line 2 stays at the same y, but its hang drops to 0 and pulls row 3 up.
	if _, err := x.ed.AgentReplace(0, len("intro"), "```"); err != nil {
		t.Fatal(err)
	}
	const delta = len("```") - len("intro")
	to, ok := x.ed.Aim(p)
	if !ok {
		t.Fatalf("press refused though the clicked row stayed in view")
	}
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: to, Clicks: 1})
	x.release()
	got, _ := x.ed.Selection()
	if got != want+delta {
		t.Errorf("click on painted row %d landed at %d (%q), want %d (%q); offscreen word starts at %d",
			lastPaintedRow, got-delta, x.text()[got:min(len(x.text()), got+12)],
			want, src[want:min(len(src), want+12)], offIdx)
	}
}

// Finding 3: for a wrapped line containing RTL text, rowPart (view/wrap.go)
// lays out each row on its own with px = w.indent(r) and base = rowStart.
// Frame records paintedRowAt{col: rowStart, px: w.indent(r)}, and aimAt then
// calls Hit on the whole-line layout l.lay() with that px, so clicking any
// continuation row after an edit above clamps to the row's first column.
func TestZZNeonMdAimOnWrappedRTLContinuationRow(t *testing.T) {
	line := "- שלום " + strings.Repeat("abcdef ", 25) + "end"
	src := "intro\n\n" + line + "\n"
	x := mdHarness(t, src)
	sz := port.Point{X: 300, Y: 300}
	neonFrameAt(x, sz)
	if x.ed.ln(2).rows() < 3 {
		t.Fatalf("setup: RTL markdown line only took %d rows", x.ed.ln(2).rows())
	}
	p := port.Point{X: x.ed.textX() + 18*testCW, Y: x.ed.rowTop(2, 1) + x.ed.lineH/2}
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	x.release()
	want, _ := x.ed.Selection()

	x.goTo(0)
	neonFrameAt(x, sz)
	if _, err := x.ed.AgentReplace(0, 0, "```\n"); err != nil {
		t.Fatal(err)
	}
	to, ok := x.ed.Aim(p)
	if !ok {
		t.Fatalf("press refused though the clicked line's text did not change")
	}
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: to, Clicks: 1})
	x.release()
	got, _ := x.ed.Selection()
	if got != want+4 {
		t.Errorf("click on wrapped RTL continuation row landed at %d, want %d (delta %d)", got-4, want, (got-4)-want)
	}
}

// rtlTestShaper is like fakeShaper, but shapes contiguous runs of Hebrew runes
// right-to-left with Cluster.RTL = true, as a real bidi shaper does.
type rtlTestShaper struct{ W float32 }

func (f rtlTestShaper) FontMetrics(port.FontSpec) port.Metrics {
	return port.Metrics{Ascent: 10, Descent: 3}
}

func (f rtlTestShaper) ShapeLine(s string, _ []port.FontRun) *port.ShapedLine {
	type item struct {
		b, l int
		rtl  bool
	}
	var items []item
	for i, r := range s {
		items = append(items, item{b: i, l: len(string(r)), rtl: r >= 0x0590 && r <= 0x05ff})
	}
	cl := make([]port.Cluster, len(items))
	x := float32(0)
	for i := 0; i < len(items); {
		j := i + 1
		for j < len(items) && items[j].rtl == items[i].rtl {
			j++
		}
		if items[i].rtl {
			for k := j - 1; k >= i; k-- {
				cl[k] = port.Cluster{Byte: int32(items[k].b), Len: int32(items[k].l), X: x, Adv: f.W, RTL: true}
				x += f.W
			}
		} else {
			for k := i; k < j; k++ {
				cl[k] = port.Cluster{Byte: int32(items[k].b), Len: int32(items[k].l), X: x, Adv: f.W}
				x += f.W
			}
		}
		i = j
	}
	return &port.ShapedLine{Text: s, Metrics: f.FontMetrics(port.FontSpec{}), Clusters: cl, Width: x}
}

// Finding 4 (small): strikethrough (view/editor.go) draws port.R(CaretX(a), ...,
// CaretX(b), ...). On RTL text "~~שלום~~", CaretX(a) is the right edge of the
// RTL run and CaretX(b) is the left edge of the closing "~~" — the same x — so
// the strikethrough rect has zero width and nothing is drawn.
func TestZZNeonMdStrikeOnRTLTextDrawsZeroWidth(t *testing.T) {
	src := "~~שלום~~\n"
	x := mdHarness(t, src)
	x.ed.Wrap = false
	c := &recCanvas{}
	x.ed.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 400, Y: 200}, Scale: 2}, c, rtlTestShaper{W: testCW})
	var strikeW float32
	for _, f := range c.fills {
		if f.c == x.ed.Theme.Text && f.r.Max.Y-f.r.Min.Y <= 2 {
			strikeW = max(strikeW, f.r.Max.X-f.r.Min.X)
		}
	}
	if strikeW <= 0 {
		t.Errorf("~~שלום~~ drew no positive-width strikethrough line (max width %v)", strikeW)
	}
}
