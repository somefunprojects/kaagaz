package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// ctlRows draws one control per row of 21 px, in the gutter.
type ctlRows struct {
	th   Theme
	draw []func(c port.Canvas, th *Theme, at port.Point)
}

func (ctlRows) Event(port.Host, port.Event)     {}
func (ctlRows) TextInput() port.TextInputClient { return nil }

func (x ctlRows) Frame(_ port.Host, _ port.FrameInfo, c port.Canvas, _ port.Shaper) {
	c.Fill(port.R(0, 0, 400, 400), x.th.Canvas)
	for i, d := range x.draw {
		d(c, &x.th, port.Point{X: 12, Y: float32(i)*21 + 10.5})
	}
}

// Each control names itself in a text frame by role, shape and the class
// of its colour, and leaves no box of fills: the shape says who acted and
// in which state (note 14 §3), and a frame can say it.
func TestControlsInTextFrames(t *testing.T) {
	for _, dark := range []bool{true, false} {
		th := Theme{Light: !dark, Code: port.FontSpec{Family: "Go Mono", Size: 13}}.Resolve()
		cases := []struct {
			want string
			draw func(c port.Canvas, th *Theme, at port.Point)
		}{
			{"checkbox:open:border", func(c port.Canvas, th *Theme, at port.Point) { Checkbox(c, th, at, BoxOpen, false, false) }},
			{"checkbox:done:dim", func(c port.Canvas, th *Theme, at port.Point) { Checkbox(c, th, at, BoxDone, false, false) }},
			{"checkbox:lapsed:warn", func(c port.Canvas, th *Theme, at port.Point) { Checkbox(c, th, at, BoxLapsed, false, false) }},
			{"mark:ring:accent", func(c port.Canvas, th *Theme, at port.Point) {
				DrawMark(c, decor.MarkRing, at, th.Space.Mark, th.You, false)
			}},
			{"mark:disc:accent", func(c port.Canvas, th *Theme, at port.Point) {
				DrawMark(c, decor.MarkDot, at, th.Space.Mark, th.You, true)
			}},
			{"mark:square:agent", func(c port.Canvas, th *Theme, at port.Point) { AgentMark(c, th, at) }},
			{"chevron:down:dim", func(c port.Canvas, th *Theme, at port.Point) { Chevron(c, th, at, true, th.Tertiary) }},
			{"tick:flat:agent", func(c port.Canvas, th *Theme, at port.Point) { ScrollTick(c, th, at.X, at.Y, th.Agent, true, "") }},
			{"button:plus:accent", func(c port.Canvas, th *Theme, at port.Point) { Plus(c, at, 4, 2, th.You) }},
		}
		x := ctlRows{th: th}
		for _, k := range cases {
			x.draw = append(x.draw, k.draw)
		}
		pal := textsurface.Palette{Names: map[port.Color]string{
			th.Canvas: "bg", th.You: "accent", th.NeedsYou: "warn", th.Tertiary: "dim", th.ControlBorder: "border", th.Agent: "agent",
		}, Plain: map[string]bool{"bg": true}}
		s := textsurface.New(x, textsurface.Options{Cols: 10, Rows: len(cases), Palette: pal})
		s.Frame(time.Now())
		d := s.Dump()
		for i, k := range cases {
			row := fmt.Sprintf("\n%02d ", i)
			at := strings.Index(d, row)
			if at < 0 {
				t.Errorf("dark=%v: %s: row %d has no legend:\n%s", dark, k.want, i, d)
				continue
			}
			line := d[at+len(row):]
			line = line[:strings.Index(line, "\n")]
			if !strings.HasPrefix(line, k.want+" ") || strings.Contains(line, "  ") {
				t.Errorf("dark=%v: row %d is %q, want %s alone", dark, i, line, k.want)
			}
		}
	}
}
