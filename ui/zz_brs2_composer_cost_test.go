package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/port"
)

type brs2UICountingShaper struct {
	base   testShaper
	shapes int
}

func (s *brs2UICountingShaper) FontMetrics(f port.FontSpec) port.Metrics {
	return s.base.FontMetrics(f)
}
func (s *brs2UICountingShaper) ShapeLine(str string, runs []port.FontRun) *port.ShapedLine {
	s.shapes++
	return s.base.ShapeLine(str, runs)
}

// SMALL (restated in r3): Typing into an open comment composer that is wholly
// in view and needs no scroll shapes no line that a plain keystroke does not,
// and costs no more than on editor (at most +1 work.Shaped for place(false)'s
// anchorRow cache hit, 0 extra ShapeLine).
func TestZZBRS2_UIComposerRelayoutsOffscreenRowsPerKey(t *testing.T) {
	var b strings.Builder
	pad := strings.Repeat("word ", 30) // ~2 rows at 900px so ~8-10 off-screen lines sit in viewH() above line 300
	for i := range 400 {
		fmt.Fprintf(&b, "line-%04d %s\n", i, pad)
	}
	base := b.String()
	l, s := chgLoop(t, map[string]string{"doc.md": base}, map[string]string{"doc.md": base}, "doc.md")
	s.size = port.Point{X: 900, Y: 400}
	s.frame()

	w := l.W
	tab := w.cur
	tv := tab.ed.TextView()
	const targetLine = 300
	from, to := tv.Text.LineStart(targetLine), tv.Text.LineEnd(targetLine)
	tab.ed.Jump(paneHost{s.h}, from, from)
	s.frame()
	s.frame()

	w.commentHere(s.h, tab, tv, from, to, 0)
	s.frame()
	s.frame()

	// Scroll file tab so the composer sits near the top of the view while still
	// wholly in view (room for targetLine's last row above it), with off-screen lines above.
	if r0, ok := tab.ed.BoxRect(composeKey); ok {
		if delta := r0.Min.Y - 40; delta > 0 {
			tab.ed.Event(paneHost{s.h}, port.ScrollEvent{Pos: port.Point{X: 100, Y: 50}, Delta: port.Point{Y: delta}})
			s.frame()
			s.frame()
		}
	}
	r, ok := tab.ed.BoxRect(composeKey)
	if !ok || r.Min.Y < 25 || r.Max.Y > s.size.Y-30 {
		t.Fatalf("premise: composer box %v (ok=%v) not wholly in view in %v", r, ok, s.size)
	}

	cs := &brs2UICountingShaper{base: testShaper{W: 8}}
	paint := func() {
		w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: 2}, &testCanvas{}, cs)
	}
	paint()
	paint()

	// Baseline: editing composer directly without revealComposer (same cost as on editor when box is already in view).
	w.comp.ed.ReplaceText(0, 0, "x")
	paint()
	paint()
	w.comp.ed.ReplaceText(1, 1, "y")
	cs.shapes = 0
	work.Start()
	done := work.Call()
	paint()
	done()
	baseWork := work.Stop()[work.Shaped]
	baseShapes := cs.shapes

	// Real keystroke path through TextInput after 2 blink frames.
	paint()
	paint()
	scrollBefore := tab.ed.ScrollY()
	cs.shapes = 0
	work.Start()
	done = work.Call()
	a, bPos := w.TextInput().Selection()
	w.TextInput().ReplaceText(a, bPos, "z")
	paint()
	done()
	gotWork := work.Stop()[work.Shaped]
	gotShapes := cs.shapes

	if tab.ed.ScrollY() != scrollBefore {
		t.Fatalf("typing into in-view composer scrolled file tab %.2f -> %.2f", scrollBefore, tab.ed.ScrollY())
	}
	if gotShapes > baseShapes || gotWork > baseWork+1 {
		t.Fatalf("typing into in-view composer relaid out off-screen file lines: work.Shaped=%d ShapeLine=%d (baseline without RevealBox: work.Shaped=%d ShapeLine=%d)",
			gotWork, gotShapes, baseWork, baseShapes)
	}
}
