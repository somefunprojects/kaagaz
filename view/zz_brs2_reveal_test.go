package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

type brs2CountingShaper struct {
	base   fakeShaper
	shapes int
}

func (s *brs2CountingShaper) FontMetrics(f port.FontSpec) port.Metrics { return s.base.FontMetrics(f) }
func (s *brs2CountingShaper) ShapeLine(str string, runs []port.FontRun) *port.ShapedLine {
	s.shapes++
	return s.base.ShapeLine(str, runs)
}

// BIG: When Box.Above is true on a wrapped line (e.g. a comment box on removed
// lines above a wrapped line), showBox calls measureUp from LineEnd(line)
// instead of LineStart(line). measureUp spends its viewH() budget on line's
// own wrapped rows and stops before reaching ny = bot - H above the box;
// settle() then expands the unmeasured lines above ny and pushes the Above box
// off-screen below the viewport (while e.boxReveal was already cleared).
func TestZZBRS2_AboveBoxOnWrappedLineLandsOffScreen(t *testing.T) {
	for _, tc := range []struct {
		name  string
		words int
	}{
		{"10_rows", 140},
		{"25_rows", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			long := strings.Repeat("word ", tc.words)
			var b strings.Builder
			for range 350 {
				b.WriteString(long + "\n")
			}
			x := newHarness(t, b.String())
			x.ed.Wrap = true
			x.frame()
			H := x.ed.viewH()

			const line = 300
			x.ed.Boxes = func(snap *buffer.Snapshot, width float32) []Box {
				return []Box{{Key: "c", At: snap.Text().LineStart(line), Above: true, Height: 63}}
			}
			x.ed.RevealBox("c")
			x.frame()

			r, ok := x.ed.BoxRect("c")
			if !ok || r.Min.Y < 0 || r.Max.Y > H+0.5 {
				t.Fatalf("Above box on wrapped line %d (%s): after RevealBox frame, box at %v (painted=%v) in view height %v",
					line, tc.name, r, ok, H)
			}
		})
	}
}

// SMALL: Revealing a box that is already in view when wrapped or variable-height
// prose rows above the viewport were never laid out does not move painted text
// on screen (lineTop is unchanged), but showBox runs measureUp unconditionally
// before checking place(false), so ScrollY jumps (shifting the scrollbar thumb)
// instead of leaving ScrollY unchanged as on editor.
func TestZZBRS2_BoxInViewChangesScrollY(t *testing.T) {
	t.Run("wrapped", func(t *testing.T) {
		long := strings.Repeat("word ", 60)
		var b strings.Builder
		for range 400 {
			b.WriteString(long + "\n")
		}
		x := newHarness(t, b.String())
		x.ed.Wrap = true
		x.frame()

		laneX := float32(testW) - 2
		x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: port.Point{X: laneX, Y: 4}})
		x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerDrag, Button: port.ButtonPrimary, Pos: port.Point{X: laneX, Y: 290}})
		x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: port.Point{X: laneX, Y: 290}})
		x.frame()
		x.frame()

		topLine := x.ed.TopLine()
		setBoxes(x, nil, testBox{"c", topLine + 1, 63})
		x.frame()
		rBefore, ok := x.ed.BoxRect("c")
		if !ok || rBefore.Min.Y < 0 || rBefore.Max.Y > x.ed.viewH() {
			t.Fatalf("premise: box at %v (ok=%v) not wholly in view", rBefore, ok)
		}

		scrollBefore := x.ed.ScrollY()
		yBefore := x.ed.lineTop(topLine + 1)
		x.ed.RevealBox("c")
		x.frame()
		scrollAfter := x.ed.ScrollY()
		yAfter := x.ed.lineTop(topLine + 1)
		if yAfter != yBefore {
			t.Fatalf("revealing box already in view moved line %d from y %.2f to %.2f", topLine+1, yBefore, yAfter)
		}
		if scrollAfter != scrollBefore {
			t.Fatalf("revealing box already in view changed ScrollY %.2f -> %.2f (lineTop unchanged at %.2f)",
				scrollBefore, scrollAfter, yAfter)
		}
	})

	t.Run("prose_wrap_off", func(t *testing.T) {
		var b strings.Builder
		for i := range 350 {
			fmt.Fprintf(&b, "# Heading %d\n", i)
		}
		rig := newProse1bRig(t, b.String(), 800, 420)
		rig.ed.Wrap = false
		rig.settle()

		laneX := float32(800) - 2
		rig.ed.Event(rig.host, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: port.Point{X: laneX, Y: 4}})
		rig.ed.Event(rig.host, port.PointerEvent{Kind: port.PointerDrag, Button: port.ButtonPrimary, Pos: port.Point{X: laneX, Y: 250}})
		rig.ed.Event(rig.host, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: port.Point{X: laneX, Y: 250}})
		rig.settle()

		top := rig.ed.TopLine()
		rig.ed.Boxes = func(snap *buffer.Snapshot, width float32) []Box {
			return []Box{{Key: "c", At: snap.Text().LineStart(top + 1), Height: 63}}
		}
		rig.frame()
		scrollBefore := rig.ed.ScrollY()
		yBefore := rig.ed.lineTop(top + 1)
		rig.ed.RevealBox("c")
		rig.frame()
		if rig.ed.lineTop(top+1) != yBefore {
			t.Fatalf("revealing box already in view moved line %d from y %.2f to %.2f", top+1, yBefore, rig.ed.lineTop(top+1))
		}
		if rig.ed.ScrollY() != scrollBefore {
			t.Fatalf("prose Wrap=false box already in view changed ScrollY %.2f -> %.2f (lineTop unchanged at %.2f)",
				scrollBefore, rig.ed.ScrollY(), yBefore)
		}
	})
}

// SMALL (restated in r3): RevealBox on a box wholly in view that needs no scroll
// shapes no line that a plain frame does not, and costs no more than on editor
// (at most +1 work.Shaped for place(false)'s anchorRow cache hit, 0 ShapeLine).
func TestZZBRS2_RevealInViewRelayoutsOffscreenRowsPerKey(t *testing.T) {
	var b strings.Builder
	pad := strings.Repeat("word ", 55)
	for i := range 400 {
		fmt.Fprintf(&b, "line-%04d %s\n", i, pad)
	}
	x := newHarness(t, b.String())
	x.ed.Wrap = true
	cs := &brs2CountingShaper{base: fakeShaper{W: testCW}}
	frame := func() {
		x.ed.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: testW, Y: testH}, Scale: 2}, &recCanvas{}, cs)
	}
	frame()

	const line = 300
	off := x.ed.text.LineStart(line)
	x.ed.Jump(x.host, off, off)
	frame()
	frame()
	setBoxes(x, nil, testBox{"c", line, 63})
	frame()
	frame()

	// Scroll down so line 300's last row and box sit near the top of the view
	// while still wholly in view (no scroll needed), with off-screen lines above.
	r0, ok := x.ed.BoxRect("c")
	if !ok {
		t.Fatal("premise: box not painted after Jump")
	}
	if delta := r0.Min.Y - (x.ed.lineH + 20); delta > 0 {
		x.ed.Event(x.host, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: delta}})
		frame()
		frame()
	}
	r, ok := x.ed.BoxRect("c")
	if !ok || r.Min.Y < x.ed.lineH || r.Max.Y > x.ed.viewH() {
		t.Fatalf("premise: box %v (ok=%v) not wholly in view with room for its line's last row (lineH=%v viewH=%v)",
			r, ok, x.ed.lineH, x.ed.viewH())
	}

	for range 2 {
		frame()
	}
	cs.shapes = 0
	work.Start()
	done := work.Call()
	frame()
	done()
	baseWork := work.Stop()[work.Shaped]
	baseShapes := cs.shapes

	// Simulate typing after 2 idle/blink frames: ShapeCache dropped off-screen lines.
	frame()
	frame()
	scrollBefore := x.ed.ScrollY()
	cs.shapes = 0
	work.Start()
	done = work.Call()
	x.ed.RevealBox("c")
	frame()
	done()
	gotWork := work.Stop()[work.Shaped]
	gotShapes := cs.shapes

	if x.ed.ScrollY() != scrollBefore {
		t.Fatalf("RevealBox on box wholly in view scrolled %.2f -> %.2f", scrollBefore, x.ed.ScrollY())
	}
	if gotShapes > baseShapes || gotWork > baseWork+1 {
		t.Fatalf("RevealBox on box wholly in view relaid out off-screen rows: work.Shaped=%d ShapeLine=%d (plain frame: work.Shaped=%d ShapeLine=%d)",
			gotWork, gotShapes, baseWork, baseShapes)
	}
}
