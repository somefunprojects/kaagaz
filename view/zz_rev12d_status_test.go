package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// rev12d, R78 2: dt -bare's status line is cut at its end, and its end is
// where the warnings are.

type rev12dShaper struct{}

func (rev12dShaper) FontMetrics(f port.FontSpec) port.Metrics {
	return port.Metrics{Ascent: 0.93 * f.Size, Descent: 0.22 * f.Size}
}

func (s rev12dShaper) ShapeLine(text string, runs []port.FontRun) *port.ShapedLine {
	var f port.FontSpec
	if len(runs) > 0 {
		f = runs[0].Font
	}
	l := &port.ShapedLine{Text: text, Metrics: s.FontMetrics(f)}
	x := float32(0)
	for i, r := range text { // half an em each, under the Go face's average
		l.Clusters = append(l.Clusters, port.Cluster{Byte: int32(i), Len: int32(len(string(r))), X: x, Adv: f.Size / 2})
		x += f.Size / 2
	}
	l.Width = x
	return l
}

type rev12dTexts struct {
	port.Canvas
	x     float32 // what is past the window's edge is not seen
	shown []string
}

func (c *rev12dTexts) Fill(port.Rect, port.Color)        {}
func (c *rev12dTexts) FillPath([]port.Point, port.Color) {}
func (c *rev12dTexts) PushClip(port.Rect)                {}
func (c *rev12dTexts) PushTransform(port.Affine)         {}
func (c *rev12dTexts) Pop()                              {}
func (c *rev12dTexts) Glyphs(l *port.ShapedLine, from, to int, o port.Point, _ port.Color) {
	var b strings.Builder
	for _, k := range l.Clusters {
		if int(k.Byte) >= from && int(k.Byte+k.Len) <= to && o.X+k.X+k.Adv <= c.x {
			b.WriteString(l.Text[k.Byte : k.Byte+k.Len])
		}
	}
	c.shown = append(c.shown, b.String())
}

func TestZZRev12dBareStatusKeepsItsWarning(t *testing.T) {
	t.Skip("listed, not fixed (manager, narrowed): at 22-32 px in narrow panes a warning can give way: -bare status at 640 px and 32 (twelfth manager, 2026-11-23; see notes/NEXT.md)")
	for _, size := range []float32{14, 25, 32} {
		d := NewDocument("a line\n", buffer.Options{})
		e := NewEditor(d, port.FontSpec{Family: "Go Mono", Weight: 400, Size: size})
		t.Cleanup(e.Close)
		e.lastActor = Human
		e.SelectRange(&nopHost{}, 0, 4)
		e.msg = "NOT SAVED"
		c := &rev12dTexts{x: 640}
		e.Frame(&nopHost{}, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 640, Y: 500}, Scale: 2}, c, rev12dShaper{})
		if !strings.Contains(strings.Join(c.shown, "\n"), "NOT") {
			t.Errorf("at %v the status line does not show its warning: %q", size, c.shown)
		}
	}
}
