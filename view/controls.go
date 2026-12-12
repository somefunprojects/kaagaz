package view

import (
	"math"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// The drawn controls of note 14 §4: checkbox, chevron, the marks (yours
// round, the agent's square), dot, the scrollbar's thumb and ticks, the
// focus bar, the comment button's plus. This file is their spec: the
// design prototype (proto/design) draws its pictures with these functions,
// so the picture and the product cannot drift apart.
//
// Shapes are drawn, not typed (note 14, rule 2): each is a polygon for
// port.Canvas.FillPath. Each control names itself to a canvas that shows
// frames in words (port.ControlNamer), as "role:shape", with the colour
// that says whose it is or what state it is in.
//
// The coordinates below are note 14's, in its px, laid on a grid whose
// unit is a share of a theme length (a checkbox's 16 units are
// Space.Check, a mark's 8 are Space.Mark, the scrollbar's 12 are
// Space.Lane): a host's face and density reach them as they reach the
// theme (R47).

// grid lays note 14's px on a control: unit k from the origin o.
type grid struct {
	o port.Point
	k float32
}

func (g grid) p(x, y float64) port.Point {
	return port.Point{X: g.o.X + float32(x)*g.k, Y: g.o.Y + float32(y)*g.k}
}

func (g grid) l(v float64) float32 { return float32(v) * g.k }

func (g grid) r(x0, y0, x1, y1 float64) port.Rect {
	return port.Rect{Min: g.p(x0, y0), Max: g.p(x1, y1)}
}

// begin and end bracket the fills of one control for a canvas that names
// controls; any other canvas paints them as they come.
func begin(c port.Canvas, name string, col port.Color) {
	if n, ok := c.(port.ControlNamer); ok {
		n.BeginControl(name, col)
	}
}

func end(c port.Canvas) {
	if n, ok := c.(port.ControlNamer); ok {
		n.EndControl()
	}
}

// ---------------------------------------------------------------- shapes

// rrect is a polygon for r with corners of radius rad.
func rrect(r port.Rect, rad float32) []port.Point {
	rad = max(0, min(rad, r.Dx()/2, r.Dy()/2))
	if rad == 0 {
		return []port.Point{r.Min, {X: r.Max.X, Y: r.Min.Y}, r.Max, {X: r.Min.X, Y: r.Max.Y}}
	}
	const n = 8
	out := make([]port.Point, 0, 4*(n+1))
	arc := func(cx, cy float32, a0 float64) {
		for i := 0; i <= n; i++ {
			a := a0 + float64(i)/n*math.Pi/2
			out = append(out, port.Point{X: cx + rad*float32(math.Cos(a)), Y: cy + rad*float32(math.Sin(a))})
		}
	}
	arc(r.Max.X-rad, r.Min.Y+rad, -math.Pi/2)
	arc(r.Max.X-rad, r.Max.Y-rad, 0)
	arc(r.Min.X+rad, r.Max.Y-rad, math.Pi/2)
	arc(r.Min.X+rad, r.Min.Y+rad, math.Pi)
	return out
}

// ringPath is a line w wide drawn inside the rounded rectangle r: the
// outer contour, then the inner one reversed (non-zero winding leaves the
// middle out), so whatever is under it shows through.
func ringPath(r port.Rect, rad, w float32) []port.Point {
	out := rrect(r, rad)
	in := rrect(port.R(r.Min.X+w, r.Min.Y+w, r.Max.X-w, r.Max.Y-w), max(0, rad-w))
	p := append(append(make([]port.Point, 0, len(out)+len(in)+2), out...), out[0], in[0])
	for i := len(in) - 1; i >= 0; i-- {
		p = append(p, in[i])
	}
	return p
}

// disc is a polygon for a circle.
func disc(at port.Point, r float32) []port.Point {
	const n = 28
	out := make([]port.Point, n)
	for i := range out {
		a := float64(i) / n * 2 * math.Pi
		out[i] = port.Point{X: at.X + r*float32(math.Cos(a)), Y: at.Y + r*float32(math.Sin(a))}
	}
	return out
}

// lineQuad is a polygon for the line a-b, w wide.
func lineQuad(a, b port.Point, w float32) []port.Point {
	dx, dy := float64(b.X-a.X), float64(b.Y-a.Y)
	l := math.Hypot(dx, dy)
	if l == 0 {
		return nil
	}
	nx, ny := float32(-dy/l)*w/2, float32(dx/l)*w/2
	return []port.Point{{X: a.X + nx, Y: a.Y + ny}, {X: b.X + nx, Y: b.Y + ny}, {X: b.X - nx, Y: b.Y - ny}, {X: a.X - nx, Y: a.Y - ny}}
}

// polyline draws a polyline w wide; from 1.5 up its joins and ends are round.
func polyline(c port.Canvas, w float32, col port.Color, pts ...port.Point) {
	for i := 0; i+1 < len(pts); i++ {
		if q := lineQuad(pts[i], pts[i+1], w); q != nil {
			c.FillPath(q, col)
		}
	}
	if w >= 1.5 {
		for _, p := range pts {
			c.FillPath(disc(p, w/2), col)
		}
	}
}

// ---------------------------------------------------------------- checkbox

// BoxState is the state a checkbox shows.
type BoxState uint8

const (
	BoxOpen     BoxState = iota // not reviewed
	BoxDone                     // reviewed: filled, neutral (finished things go quiet)
	BoxLapsed                   // reviewed, then the lines changed
	BoxPartial                  // some parts reviewed (a group)
	BoxDisabled                 // cannot be marked (the reason is in words beside it)
)

var boxNames = [...]string{"open", "done", "lapsed", "partial", "disabled"}

func (s BoxState) String() string { return boxNames[s] }

// boxOf is the checkbox of an item's mark state.
var boxOf = [...]BoxState{MarkOpen: BoxOpen, MarkDone: BoxDone, MarkChanged: BoxLapsed, MarkBlocked: BoxDisabled}

// Checkbox draws the checkbox centred at at, Space.Check square. focus
// rings it in You; hover darkens an open one's border.
func Checkbox(c port.Canvas, th *Theme, at port.Point, s BoxState, focus, hover bool) {
	sz := th.Space.Check
	g := grid{port.Point{X: at.X - sz/2, Y: at.Y - sz/2}, sz / 16}
	box, rad := g.r(0, 0, 16, 16), g.l(4)
	name, col := "checkbox:"+s.String(), th.Tertiary
	switch s {
	case BoxOpen:
		col = th.ControlBorder
		if hover {
			col = th.Secondary
		}
	case BoxLapsed:
		col = th.NeedsYou
	case BoxDisabled:
		col = th.Hairline
	}
	if focus {
		name += ",focus"
	}
	begin(c, name, col)
	defer end(c)
	if focus {
		c.FillPath(ringPath(g.r(-3, -3, 19, 19), g.l(7), g.l(2)), th.Tints.Focus)
	}
	check := []port.Point{g.p(4, 8.2), g.p(7, 11.2), g.p(12, 5)}
	switch s {
	case BoxOpen, BoxPartial, BoxLapsed:
		c.FillPath(ringPath(box, rad, g.l(1.5)), col)
	case BoxDone:
		c.FillPath(rrect(box, rad), col)
		polyline(c, g.l(1.8), th.Canvas, check...)
	case BoxDisabled:
		c.FillPath(ringPath(box, rad, g.l(1)), col)
		polyline(c, g.l(1), th.ControlBorder, g.p(4, 12), g.p(12, 4))
	}
	switch s {
	case BoxLapsed:
		c.FillPath(disc(g.p(8, 8), g.l(2.5)), col)
	case BoxPartial:
		polyline(c, g.l(1.8), col, g.p(4.5, 8), g.p(11.5, 8))
	}
}

// ---------------------------------------------------------------- marks

var shapeNames = map[decor.MarkShape]string{
	decor.MarkRing: "ring", decor.MarkDot: "disc", decor.MarkCheck: "check",
	decor.MarkRingDot: "ringdot", decor.MarkStruck: "struck", decor.MarkSquare: "square",
}

// DrawMark draws a mark size across (Space.Mark in a gutter) centred at
// at. Yours are round: a ring while a draft, a disc once sent; the
// agent's is a 7 px square. strong draws the line of a ring heavier (the
// mark of the comment in hand).
func DrawMark(c port.Canvas, shape decor.MarkShape, at port.Point, size float32, col port.Color, strong bool) {
	g := grid{port.Point{X: at.X - size/2, Y: at.Y - size/2}, size / 8}
	w := g.l(1.5)
	if strong {
		w = g.l(2)
	}
	begin(c, "mark:"+shapeNames[shape], col)
	defer end(c)
	box := g.r(0, 0, 8, 8)
	switch shape {
	case decor.MarkRing, decor.MarkRingDot, decor.MarkStruck:
		c.FillPath(ringPath(box, g.l(4), w), col)
	case decor.MarkDot:
		c.FillPath(disc(at, g.l(4)), col)
	case decor.MarkCheck:
		polyline(c, w, col, g.p(0.6, 4.2), g.p(3, 6.8), g.p(7.6, 1.2))
	case decor.MarkSquare:
		c.FillPath(rrect(g.r(0.5, 0.5, 7.5, 7.5), g.l(1)), col)
	}
	switch shape {
	case decor.MarkRingDot:
		c.FillPath(disc(at, g.l(1.3)), col)
	case decor.MarkStruck:
		polyline(c, w, col, g.p(0, 8), g.p(8, 0))
	}
}

// AgentMark is the agent's mark: its square, in Agent.
func AgentMark(c port.Canvas, th *Theme, at port.Point) {
	DrawMark(c, decor.MarkSquare, at, th.Space.Mark, th.Agent, false)
}

// Dot is the round state dot (needs you, failed, your own), 6 px at the
// code size of note 14.
func Dot(c port.Canvas, th *Theme, at port.Point, col port.Color) {
	begin(c, "dot:disc", col)
	c.FillPath(disc(at, th.Space.Mark*3/8), col)
	end(c)
}

// ReasonMark is the mark before a reason's words (note 14 §7.2): an amber
// dot for a suspicion, a small grey dot for a hint. Never a pill.
func ReasonMark(c port.Canvas, th *Theme, at port.Point, r CellRole) {
	switch r {
	case CellSuspicion:
		Dot(c, th, at, th.NeedsYou)
	default:
		begin(c, "dot:fact", th.Tertiary)
		c.FillPath(disc(at, th.Space.Fact/2), th.Tertiary)
		end(c)
	}
}

// LaneBar is a lane's progress in the review's lane strip (note 14 §7.2),
// across r: the part marked filled grey (done is grey, never green), the
// lapsed part amber after it, the rest a hairline track.
func LaneBar(c port.Canvas, th *Theme, r port.Rect, done, lapsed, total int) {
	begin(c, "bar:lane", th.Tertiary)
	c.Fill(r, th.Hairline)
	if total > 0 {
		x := func(n int) float32 { return r.Min.X + r.Dx()*float32(min(n, total))/float32(total) }
		c.Fill(port.R(r.Min.X, r.Min.Y, x(done), r.Max.Y), th.Tertiary)
		c.Fill(port.R(x(done), r.Min.Y, x(done+lapsed), r.Max.Y), th.NeedsYou)
	}
	end(c)
}

// ---------------------------------------------------------------- chevron, plus

// Chevron is the disclosure mark, Space.Mark across, centred at at:
// pointing right (closed) or down (open).
func Chevron(c port.Canvas, th *Theme, at port.Point, open bool, col port.Color) {
	g := grid{at, th.Space.Mark / 8}
	if open {
		begin(c, "chevron:down", col)
		polyline(c, g.l(1.5), col, g.p(-4, -2), g.p(0, 2), g.p(4, -2))
	} else {
		begin(c, "chevron:right", col)
		polyline(c, g.l(1.5), col, g.p(-2, -4), g.p(2, 0), g.p(-2, 4))
	}
	end(c)
}

// ChevronBack is Chevron pointing left: the arrow back along a path.
func ChevronBack(c port.Canvas, th *Theme, at port.Point, col port.Color) {
	g := grid{at, th.Space.Mark / 8}
	begin(c, "chevron:left", col)
	polyline(c, g.l(1.5), col, g.p(2, -4), g.p(-2, 0), g.p(2, 4))
	end(c)
}

// Plus is the comment button's plus: arms arm long either side of at, w
// wide.
func Plus(c port.Canvas, at port.Point, arm, w float32, col port.Color) {
	begin(c, "button:plus", col)
	polyline(c, w, col, port.Point{X: at.X - arm, Y: at.Y}, port.Point{X: at.X + arm, Y: at.Y})
	polyline(c, w, col, port.Point{X: at.X, Y: at.Y - arm}, port.Point{X: at.X, Y: at.Y + arm})
	end(c)
}

// triangleSize is the disclosure triangle's size, scaled to the theme's mark.
func triangleSize(th *Theme) float32 { return max(th.Space.Bar, th.Space.Mark*0.75) }

// Triangle draws a small filled disclosure triangle centred at at, scaled to
// Space.Mark: pointing right (closed) or down (open). buf is the caller's
// scratch for the path (canvases copy it before FillPath returns).
func Triangle(c port.Canvas, th *Theme, at port.Point, down bool, col port.Color, buf *[3]port.Point) {
	sz := triangleSize(th)
	if down {
		begin(c, "change:triangle-down", col)
		*buf = [3]port.Point{
			{X: at.X - sz*0.5, Y: at.Y - sz*0.35},
			{X: at.X + sz*0.5, Y: at.Y - sz*0.35},
			{X: at.X, Y: at.Y + sz*0.55},
		}
	} else {
		begin(c, "change:triangle-right", col)
		*buf = [3]port.Point{
			{X: at.X - sz*0.35, Y: at.Y - sz*0.5},
			{X: at.X + sz*0.55, Y: at.Y},
			{X: at.X - sz*0.35, Y: at.Y + sz*0.5},
		}
	}
	c.FillPath(buf[:], col)
	end(c)
}

// ---------------------------------------------------------------- scrollbar, focus bar

// ScrollThumb draws the scrollbar's thumb in the lane (Space.Lane wide)
// whose right edge is x1, over the rows y0..y1; from and to are the shares
// of the text in view. Faint at rest, stronger while active.
func ScrollThumb(c port.Canvas, th *Theme, x1, y0, y1, from, to float32, active bool) {
	g := grid{port.Point{X: x1, Y: y0}, th.Space.Lane / 12}
	col := th.Tints.Pill // the same 12 % of Text
	if active {
		col = th.Tints.ThumbActive
	}
	h := y1 - y0
	begin(c, "scroll:thumb", col)
	pill(c, port.R(g.p(-9, 0).X, y0+from*h, g.p(-3, 0).X, y0+to*h), g.l(3), col)
	end(c)
}

// pillSteps is how many rect steps round each end of a pill.
const pillSteps = 3

// pill fills r with its ends rounded by radius rad, from rect fills only:
// a stair of pillSteps rows each end. Not a path: a GPU port packs paths
// into an atlas shared with the glyphs, and a path that changes size or
// place each frame (the thumb as the text grows) changes how the glyphs'
// edges come out (giosurface's TestAnchoredInsertChangesShadesNotPositions).
func pill(c port.Canvas, r port.Rect, rad float32, col port.Color) {
	rad = min(rad, (r.Max.X-r.Min.X)/2, (r.Max.Y-r.Min.Y)/2)
	if rad <= 0 {
		c.Fill(r, col)
		return
	}
	c.Fill(port.R(r.Min.X, r.Min.Y+rad, r.Max.X, r.Max.Y-rad), col)
	dy := rad / pillSteps
	for i := range pillSteps {
		v := rad - (float32(i)+0.5)*dy // from the circle's centre row
		in := rad - float32(math.Sqrt(float64(rad*rad-v*v)))
		y := float32(i) * dy
		c.Fill(port.R(r.Min.X+in, r.Min.Y+y, r.Max.X-in, r.Min.Y+y+dy), col)
		c.Fill(port.R(r.Min.X+in, r.Max.Y-y-dy, r.Max.X-in, r.Max.Y-y), col)
	}
}

// ScrollTick draws a tick at the lane's right edge x1, its top at y: a
// small square, or for the agent a flat bar twice as wide (its shape,
// not only its hue). role says what it marks ("caret", "comment"); a
// text frame shows it as "tick-ROLE:shape", or "tick:shape" with none.
func ScrollTick(c port.Canvas, th *Theme, x1, y float32, col port.Color, agent bool, role string) {
	g := grid{port.Point{X: x1, Y: y}, th.Space.Lane / 12}
	name := "tick"
	if role != "" {
		name += "-" + role
	}
	if agent {
		begin(c, name+":flat", col)
		c.Fill(g.r(-6, 0, 0, 2), col)
	} else {
		begin(c, name+":square", col)
		c.Fill(g.r(-3, 0, 0, 3), col)
	}
	end(c)
}

// CutFade fades the text of a row cut by the text area's edge into the
// row's background bg (opaque) over x0..x1 (Space.Fade): fully bg at x1
// when right, at x0 when not. It is drawn in steps of half a Space.Unit:
// a port fills flat colours only. A text frame names it in the canvas's
// colour, whatever bg is.
func CutFade(c port.Canvas, th *Theme, x0, x1, top, bot float32, right bool, bg port.Color) {
	name := "fade:left"
	if right {
		name = "fade:right"
	}
	begin(c, name, th.Canvas)
	step := max(th.Space.Divider, th.Space.Unit/2)
	n := int(math.Ceil(float64((x1 - x0) / step)))
	for i := range n {
		a := float64(i+1) / float64(n) // the band at the cut edge is fully bg
		if !right {
			a = float64(n-i) / float64(n)
		}
		xa := x0 + float32(i)*step
		c.Fill(port.R(xa, top, min(x1, xa+step), bot), WithAlpha(bg, a))
	}
	end(c)
}

// FocusBar is the bar, Space.Bar wide, left of the row that has the keys,
// from x over top..bot.
func FocusBar(c port.Canvas, th *Theme, x, top, bot float32) {
	begin(c, "focus:bar", th.You)
	c.Fill(port.R(x, top, x+th.Space.Bar, bot), th.You)
	end(c)
}

// KeyCap is the box of a key hint (note 14 §4): r, a hairline in the
// control border, corners of Space.Unit. The key's words are the
// caller's, in the interface face.
func KeyCap(c port.Canvas, th *Theme, r port.Rect) {
	begin(c, "keycap", th.ControlBorder)
	c.FillPath(ringPath(r, th.Space.Unit, th.Space.Divider), th.ControlBorder)
	end(c)
}
