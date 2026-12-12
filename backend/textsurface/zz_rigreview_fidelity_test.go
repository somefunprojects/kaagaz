package textsurface_test

// Rig review (2026-11-20): what a text frame cannot tell from what a real
// surface draws. Each test paints two frames a person would tell apart at
// a glance and asks that the dumps differ. HOLES: they fail today.
//
// The scenario runner now refuses text without contrast on its own
// (testrig/zz_rigreview_selfcheck.go); these are the surface's own blind
// spots, for whoever decides how much a text frame is meant to say. Not
// tested here because the tiers caught it: text a few px off its row or
// column lands in the same cell (view's tests and the golden frames caught
// a 3 px, 7 px shift).

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
)

// painter is a client that paints with a function.
type painter struct {
	paint func(c port.Canvas, s port.Shaper)
}

func (p painter) Event(port.Host, port.Event) {}
func (p painter) Frame(_ port.Host, _ port.FrameInfo, c port.Canvas, s port.Shaper) {
	p.paint(c, s)
}
func (p painter) TextInput() port.TextInputClient { return nil }

const (
	rigBg   port.Color = 0x1e1f22ff
	rigText port.Color = 0xd7dae0ff
)

func rigDump(paint func(c port.Canvas, s port.Shaper)) string {
	pal := textsurface.Palette{Names: map[port.Color]string{rigBg: "bg"}, Plain: map[string]bool{"bg": true}}
	sf := textsurface.New(painter{paint}, textsurface.Options{Cols: 30, Rows: 4, Palette: pal})
	sf.Frame(time.Now())
	return sf.Dump()
}

func line(c port.Canvas, s port.Shaper, text string, x, top float32, col port.Color) {
	l := s.ShapeLine(text, []port.FontRun{{Len: len(text), Font: port.FontSpec{Family: "Go Mono", Size: 14}}})
	c.Glyphs(l, 0, len(text), port.Point{X: x, Y: top + l.Metrics.Ascent}, col)
}

// HOLE: text in the colour of its background dumps exactly as readable
// text does (a text colour is listed in the legend only when the palette
// names it and lists the name). Mutation that proved it: view.DarkTheme's
// StyleText set to the theme's Bg left every package of the fast tier
// green, the pixel tests of backend/giosurface included.
func TestZZRigReviewInvisibleTextDumpsDifferently(t *testing.T) {
	frame := func(col port.Color) string {
		return rigDump(func(c port.Canvas, s port.Shaper) {
			c.Fill(port.R(0, 0, 240, 84), rigBg)
			line(c, s, "can you read this", 8, 21, col)
		})
	}
	if seen, hidden := frame(rigText), frame(rigBg); seen == hidden {
		t.Errorf("text drawn in its background's colour and text drawn in the text colour give the same frame:\n%s", hidden)
	}
}

// HOLE: the shaper takes no notice of the font: text asked for at three
// times the size, bold, in another family has the same advances and the
// same frame. Mutation that proved it: every label of the workspace (ui
// label) shaped at three times its size in bold italic Zapfino left the fast tier green.
// (The editor's own text is covered: backend/giosurface's pixel tests caught
// the same mutation in view, where a GPU is present.)
func TestZZRigReviewFontDumpsDifferently(t *testing.T) {
	frame := func(f port.FontSpec) string {
		return rigDump(func(c port.Canvas, s port.Shaper) {
			c.Fill(port.R(0, 0, 240, 84), rigBg)
			l := s.ShapeLine("some text", []port.FontRun{{Len: 9, Font: f}})
			c.Glyphs(l, 0, 9, port.Point{X: 8, Y: 21 + l.Metrics.Ascent}, rigText)
		})
	}
	a := frame(port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
	b := frame(port.FontSpec{Family: "Zapfino", Weight: 900, Italic: true, Size: 42})
	if a == b {
		t.Errorf("14 px Go Mono and 42 px bold italic Zapfino give the same frame:\n%s", a)
	}
}
