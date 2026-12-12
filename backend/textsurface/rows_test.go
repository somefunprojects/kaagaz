package textsurface_test

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
)

// rowsClient draws one line of text at a given top, a gutter mark centred
// on it (drawn before the text, as a gutter is), an underline under it and
// a separator just under the boundary above it.
type rowsClient struct{ top float32 }

func (rowsClient) Event(port.Host, port.Event)     {}
func (rowsClient) TextInput() port.TextInputClient { return nil }

func (c rowsClient) Frame(_ port.Host, _ port.FrameInfo, cv port.Canvas, sh port.Shaper) {
	const h = 21
	mid := c.top + h/2
	cv.FillPath([]port.Point{{X: 3, Y: mid - 4.96}, {X: 12.92, Y: mid + 4.96}}, red)
	l := sh.ShapeLine("hello", []port.FontRun{{Len: 5, Font: port.FontSpec{Family: "Go Mono", Size: 14}}})
	cv.Glyphs(l, 0, len(l.Text), port.Point{X: 24, Y: c.top + l.Metrics.Ascent}, white)
	cv.Fill(port.R(24, c.top+h-1, 64, c.top+h), red)
	cv.Fill(port.R(24, c.top+0.5, 64, c.top+1.5), blue)
}

const (
	red   port.Color = 0xff0000ff
	blue  port.Color = 0x0000ffff
	white port.Color = 0xffffffff
)

// One rule for rows: whatever the line's offset into a cell, its mark and
// its underline are in the row of its text; a separator at its top edge
// is under the line above.
func TestMarksShareTheirLinesRow(t *testing.T) {
	pal := textsurface.Palette{Names: map[port.Color]string{red: "warn", blue: "accent", white: "fg"}}
	for _, top := range []float32{5, 10.5, 416 - 21*16, 20} {
		s := textsurface.New(rowsClient{top}, textsurface.Options{Cols: 20, Rows: 6, Palette: pal})
		s.Frame(time.Now())
		g := s.Grid()
		row := -1
		for r := 0; r < g.Rows; r++ {
			if g.At(r, 3).Text == "h" {
				row = r
			}
		}
		if row < 0 {
			t.Fatalf("top %v: no text", top)
		}
		kinds := func(r, c int) (ks []textsurface.MarkKind) {
			for _, m := range g.At(r, c).Marks {
				if m.Color == red {
					ks = append(ks, m.Kind)
				}
			}
			return ks
		}
		if len(kinds(row, 1)) != 1 || len(kinds(row, 4)) != 1 {
			t.Errorf("top %v: text in row %d, mark %v and underline %v there; frame:\n%s", top, row, kinds(row, 1), kinds(row, 4), s.Dump())
		}
		if row > 0 && len(g.At(row, 4).Marks) != 1 {
			t.Errorf("top %v: the separator above the line is filed with it:\n%s", top, s.Dump())
		}
	}
}
