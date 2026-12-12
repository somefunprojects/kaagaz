package textsurface_test

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
)

// ctlClient draws a line of text at top with a named control in the
// gutter beside it (a ring of two paths, a control nested in it), one
// clipped out of sight, and a plain fill after them.
type ctlClient struct{ top float32 }

func (ctlClient) Event(port.Host, port.Event)     {}
func (ctlClient) TextInput() port.TextInputClient { return nil }

func (c ctlClient) Frame(_ port.Host, _ port.FrameInfo, cv port.Canvas, sh port.Shaper) {
	n := cv.(port.ControlNamer)
	mid := c.top + 10
	l := sh.ShapeLine("hello", []port.FontRun{{Len: 5, Font: port.FontSpec{Family: "Go Mono", Size: 14}}})
	cv.Glyphs(l, 0, len(l.Text), port.Point{X: 40, Y: c.top + l.Metrics.Ascent}, white)

	n.BeginControl("mark:ring", red)
	cv.FillPath([]port.Point{{X: 4, Y: mid - 6}, {X: 16, Y: mid - 6}, {X: 16, Y: mid + 6}, {X: 4, Y: mid + 6}}, red)
	n.BeginControl("dot:disc", blue) // part of the ring
	cv.FillPath([]port.Point{{X: 8, Y: mid - 2}, {X: 12, Y: mid + 2}}, blue)
	n.EndControl()
	n.EndControl()

	cv.PushClip(port.R(100, 0, 110, 10))
	n.BeginControl("checkbox:open", blue) // nothing of it is in sight
	cv.FillPath([]port.Point{{X: 4, Y: mid - 6}, {X: 16, Y: mid + 6}}, blue)
	n.EndControl()
	cv.Pop()

	cv.Fill(port.R(40, c.top+19, 80, c.top+20), red) // an underline, as before
}

// A control that names itself is one legend item over the columns it
// covers, in the row of the line beside it, whatever the offset of the
// line into a cell; its fills leave nothing else, a control inside it is
// part of it, and one out of sight is not listed.
func TestControlsNameThemselves(t *testing.T) {
	pal := textsurface.Palette{Names: map[port.Color]string{red: "warn", blue: "accent", white: "fg"}}
	for _, top := range []float32{0, 5, 10.5, 21*3 - 4} {
		s := textsurface.New(ctlClient{top}, textsurface.Options{Cols: 20, Rows: 6, Palette: pal})
		s.Frame(time.Now())
		g := s.Grid()
		row := -1
		for r := 0; r < g.Rows; r++ {
			if strings.Contains(g.RowText(r), "hello") {
				row = r
			}
		}
		if row < 0 {
			t.Fatalf("top %v: no text", top)
		}
		d := s.Dump()
		legend := d[strings.Index(d, "-- legend --"):]
		want := "under:warn 5-9  mark:ring:warn 0-1"
		if got := legend[strings.Index(legend, "\n")+1:]; !strings.Contains(got, want) || strings.Count(got, "\n") != 1 {
			t.Errorf("top %v: text in row %d; want only %q in its legend; frame:\n%s", top, row, want, d)
		}
		if strings.Contains(d, "accent") || strings.Contains(d, "checkbox") {
			t.Errorf("top %v: a control inside another, or one out of sight, was listed:\n%s", top, d)
		}
	}
}
