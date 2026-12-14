package ui

// Passing reviewer guards for the hover look (a95ec1c00 over editor):
// the box under the sticky band and inside the text area. The text area's
// edges here are found by what the editor answers about a point (GutterAt,
// InLane), never by TextSpan, the paint's own measure.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// revTextLeft is the window x where the text area begins on the row at
// window y of a pane whose body is body: the first x GutterAt does not claim.
func revTextLeft(ed *view.Editor, body port.Rect, y float32) float32 {
	for x := float32(0); x < body.Dx(); x++ {
		if _, g := ed.GutterAt(port.Point{X: x, Y: y - body.Min.Y}); !g {
			return body.Min.X + x
		}
	}
	return body.Max.X
}

// revLaneLeft is the window x where the scrollbar's zone begins on the row
// at window y (InLane), the body's right when there is none.
func revLaneLeft(ed *view.Editor, body port.Rect, y float32) float32 {
	for x := float32(0); x < body.Dx(); x++ {
		if ed.InLane(port.Point{X: x, Y: y - body.Min.Y}) {
			return body.Min.X + x
		}
	}
	return body.Max.X
}

// revInsideText fails unless box b lies within the text area of ed's pane
// (left of it the gutter, right of it the lane), measured on row y.
func revInsideText(t *testing.T, ed *view.Editor, body port.Rect, y float32, b hpBox) (left, right float32) {
	t.Helper()
	left, right = revTextLeft(ed, body, y), revLaneLeft(ed, body, y)
	if !b.ok {
		t.Fatalf("no box painted (body %v, text area [%v, %v])", body, left, right)
	}
	if b.box.Min.X < left || b.box.Max.X > right {
		t.Fatalf("box %v outside the text area [%v, %v] (body %v)", b.box, left, right, body)
	}
	return left, right
}

// revWantBoxAtLeft is wantBox for a name that may sit at the text area's
// left edge: the box never reaches over the gutter, so its text is at the
// name's x when the box fits right of the gutter, else one pad right of the
// text area's left (the box's own left).
func (r *hovRig) revWantBoxAtLeft(b hpBox, body port.Rect, rowTop, nameX float32, lines []string, p port.Point) {
	r.t.Helper()
	r.wantBox(b, body, rowTop, -1, lines, p)
	th := r.w.th
	pad := th.Space.BoxPad + max(1, th.Space.Divider)
	left := revTextLeft(r.w.cur.ed, body, p.Y)
	want := nameX
	if nameX-pad < left {
		want = left + pad
		if b.box.Min.X != left {
			r.t.Fatalf("box %v not at the text area's left %v", b.box, left)
		}
	}
	if b.first.X != want {
		r.t.Fatalf("text at x %v, want %v (the name at %v, text area from %v)", b.first.X, want, nameX, left)
	}
}

// revFarSrc: a name far right on its row, a name at column 0 lower.
const revFarSrc = "package a\n\n\n\n\nvar (\nHelper = 1\n)\n\nvar " + "ZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZ" + ", Name = 1, 2\n"

const revWideText = "HVSIG func Name() and a few more words to be wide"

// Guard (promise 2, split): in either pane of a split, a far-right name's
// box ends at that pane's lane, a column-0 name's box begins at that pane's
// gutter edge; the left pane's box never reaches the right pane.
func TestZZRevHoverLookGuardSplitPanes(t *testing.T) {
	for _, side := range []paneID{paneLeft, paneRight} {
		t.Run(fmt.Sprintf("side_%d", side), func(t *testing.T) {
			r := newHovRig(t, map[string]string{"a.go": revFarSrc})
			r.size = port.Point{X: 1600, Y: 400}
			r.hframe()
			r.w.Run(r.h, CmdTabSplit)
			r.hframe()
			ed, body := r.w.sides[side].cur.ed, r.w.bodyOf(side)
			if ed == nil || body.Dx() <= 0 || r.w.bodyOf(paneRight).Dx() <= 0 {
				t.Fatalf("premise: no split (body %v)", body)
			}
			for _, tc := range []struct{ needle, text string }{{"Name =", revWideText}, {"Helper = 1", "HVSIG func Helper()"}} {
				r.w.hoverEnd()
				r.hframe()
				x, top, ok := ed.CharInView(strings.Index(revFarSrc, tc.needle) + 1)
				if !ok {
					t.Fatalf("premise: %q not in view", tc.needle)
				}
				p := port.Point{X: body.Min.X + x + 1, Y: body.Min.Y + top + r.w.th.RowHeight(r.w.th.Code)/2}
				if !in(body, p) {
					t.Fatalf("premise: %q at %v outside body %v", tc.needle, p, body)
				}
				r.shownAt(p, tc.text)
				b, _ := paintBoxAt(r, 2, "HV")
				left, right := revInsideText(t, ed, body, p.Y, b)
				if tc.needle == "Name =" && b.box.Max.X != right {
					t.Fatalf("far-right box %v not at the lane's left %v", b.box, right)
				}
				if tc.needle == "Helper = 1" && b.box.Min.X != left {
					t.Fatalf("column-0 box %v not at the text's left %v", b.box, left)
				}
			}
		})
	}
}

// Guard (promise 2, resize): after the window narrows, the far-right box ends
// at the new lane's left, not the old one's.
func TestZZRevHoverLookGuardAfterResize(t *testing.T) {
	r := newHovRig(t, map[string]string{"a.go": revFarSrc})
	r.size = port.Point{X: 900, Y: 400}
	r.hframe()
	r.size = port.Point{X: 640, Y: 400}
	r.hframe()
	p := r.on("Name =", 1)
	r.shownAt(p, revWideText)
	b, _ := paintBoxAt(r, 2, "HV")
	body := r.w.fileRect()
	_, right := revInsideText(t, r.w.cur.ed, body, p.Y, b)
	if b.box.Max.X != right || right >= body.Max.X {
		t.Fatalf("box %v not at the narrowed lane's left %v (body %v)", b.box, right, body)
	}
}

// Guard (promise 2, gutter width): at 999 and 1000 lines (the first width
// past the 3 digits the gutter always has) a column-0 name's box begins at the
// gutter's edge, and the edge moves right by the fourth digit.
func TestZZRevHoverLookGuardGutterGrows(t *testing.T) {
	head := "package a\n\n\n\n\nvar (\nHelper = 1\n)\n"
	lefts := map[int]float32{}
	for _, lines := range []int{999, 1000} {
		src := head + strings.Repeat("\n", lines-strings.Count(head, "\n")-1)
		if got := strings.Count(src, "\n") + 1; got != lines {
			t.Fatalf("premise: %d lines, want %d", got, lines)
		}
		r := newHovRig(t, map[string]string{"a.go": src})
		r.size = port.Point{X: 900, Y: 400}
		r.hframe()
		p := r.on("Helper = 1", 1)
		r.shownAt(p, "HVSIG func Helper()")
		b, _ := paintBoxAt(r, 2, "HV")
		body := r.w.fileRect()
		left, _ := revInsideText(t, r.w.cur.ed, body, p.Y, b)
		if b.box.Min.X != left {
			t.Fatalf("%d lines: box %v not at the gutter's edge %v", lines, b.box, left)
		}
		lefts[lines] = left
	}
	if lefts[1000] <= lefts[999] {
		t.Fatalf("premise: the 4-digit gutter %v not wider than the 3-digit %v", lefts[1000], lefts[999])
	}
}

// Guard (promise 2): a text area narrower than the box's two pads (a narrow
// pane, a 5-digit gutter, the lane) paints nothing and asks nothing.
func TestZZRevHoverLookGuardTextAreaTooNarrow(t *testing.T) {
	src := revFarSrc + strings.Repeat("\n", 10000)
	r := newHovRig(t, map[string]string{"a.go": src})
	r.size = port.Point{X: 300, Y: 400}
	r.hframe()
	p := r.on("Helper = 1", 1)
	body := r.w.fileRect()
	l, rt := revTextLeft(r.w.cur.ed, body, p.Y), revLaneLeft(r.w.cur.ed, body, p.Y)
	th := r.w.th
	th.Space.BoxPad = (rt-l)/2 - max(1, th.Space.Divider) + 1 // two pads: just over the text area
	r.w.SetTheme(th)
	r.hframe()
	pad := th.Space.BoxPad + max(1, th.Space.Divider)
	if body.Dx() <= 2*pad || rt-l >= 2*pad {
		t.Fatalf("premise: text area [%v, %v] in body %v, two pads %v", l, rt, body, 2*pad)
	}
	r.shownAt(p, "HVSIG func Helper()")
	r.ch.inval, r.ch.byHover = 0, 0
	b, _ := paintBoxAt(r, 2, "HV")
	if b.ok || b.marks != 0 || r.w.hov.drawn {
		t.Fatalf("painted in a text area too narrow: %+v", b)
	}
	if r.ch.byHover != 0 {
		t.Fatalf("the unpainted box asked %d frames", r.ch.byHover)
	}
}

// revUnder finds the name whose row's top is k rows under the band's bottom.
func revUnder(t *testing.T, r *hovRig, src string, band port.Rect, k int) (string, float32) {
	t.Helper()
	lh := r.w.th.RowHeight(r.w.th.Code)
	for i := range 60 {
		name := fmt.Sprintf("Name%02d", i)
		top, _, _, ok := r.w.cur.ed.RowInView(strings.Index(src, name))
		if ok && top-band.Max.Y-float32(k)*lh > -0.5 && top-band.Max.Y-float32(k)*lh < 0.5 {
			return name, top
		}
	}
	t.Fatalf("premise: no name %d rows under the band", k)
	return "", 0
}

// Guard (promise 1, width): the box is as wide as the lines it shows. A long
// line the band drops never widens it; the same line kept does.
func TestZZRevHoverLookGuardWidthOfShownLines(t *testing.T) {
	r, src, band := hlSticky(t)
	th := r.w.th
	pad := th.Space.BoxPad + max(1, th.Space.Divider)
	long := "HVLONG " + strings.Repeat("w", 25)
	text := "func Helper() HVSIG\n" + long
	// k=2: room for one line only (the 3rd line under the band)
	name, _ := revUnder(t, r, src, band, 2)
	r.shownAt(r.hlAt(src, name), text)
	b, c := paintBoxAt(r, 2, "HV")
	if !b.ok || len(b.lines) != 1 {
		t.Fatalf("premise: one line under the band, got %+v", b)
	}
	if want := r.w.width("func Helper() HVSIG") + 2*pad; b.box.Dx() != want {
		t.Fatalf("box %v wide %v, want %v: the dropped long line widened it", b.box, b.box.Dx(), want)
	}
	for _, g := range c.glyphs {
		if strings.HasPrefix(g.text, "HVLONG") {
			t.Fatal("the dropped line was painted")
		}
	}
	// k=3: room for both lines
	r.w.hoverEnd()
	r.hframe()
	name, _ = revUnder(t, r, src, band, 3)
	r.shownAt(r.hlAt(src, name), text)
	b, _ = paintBoxAt(r, 2, "HV")
	if !b.ok || len(b.lines) != 2 {
		t.Fatalf("premise: two lines under the band, got %+v", b)
	}
	if want := r.w.width(long) + 2*pad; b.box.Dx() != want {
		t.Fatalf("box %v wide %v, want %v (the kept long line); lines %q body %v", b.box, b.box.Dx(), want, b.lines, r.w.fileRect())
	}
}

// Guard (promise 1, nothing else changes): on the 1st and 2nd line under the
// band no box, no frame asked by the paint or by moving off, no new ask, the
// hover kept; the 3rd line shows exactly the first line, under the band.
func TestZZRevHoverLookGuardFirstLinesUnderBand(t *testing.T) {
	r, src, band := hlSticky(t)
	body := r.w.fileRect()
	for k, want := range []int{0, 0, 1, 2} {
		t.Run(fmt.Sprintf("line_%d_under", k+1), func(t *testing.T) {
			r.w.hoverEnd()
			r.hframe()
			name, top := revUnder(t, r, src, band, k)
			p := r.hlAt(src, name)
			r.shownAt(p, hlText)
			r.ch.inval, r.ch.byHover = 0, 0
			b, _ := paintBoxAt(r, 2, "HV")
			b2, _ := paintBoxAt(r, 2, "HV") // a second frame changes nothing
			if b.ok != b2.ok || b.box != b2.box {
				t.Fatalf("two frames differ: %+v then %+v", b, b2)
			}
			if want == 0 {
				if b.ok || b.marks != 0 || r.w.hov.drawn {
					t.Fatalf("painted with no room: %+v", b)
				}
				if r.ch.byHover != 0 {
					t.Fatalf("the unpainted hover asked %d frames", r.ch.byHover)
				}
				if r.w.hoverShown() == "" {
					t.Fatal("the hover was not kept")
				}
				select {
				case a := <-r.asks:
					t.Fatalf("a new ask %+v", a.q)
				default:
				}
				r.move(port.Point{X: body.Min.X + 2, Y: p.Y}) // the gutter: no name
				if r.ch.byHover != 0 {
					t.Fatalf("moving off an unpainted hover asked %d frames", r.ch.byHover)
				}
				return
			}
			if !b.ok || len(b.lines) != want || b.box.Min.Y < body.Min.Y+band.Max.Y || b.box.Max.Y != body.Min.Y+top {
				t.Fatalf("box %+v, want %d lines under the band's bottom %v on the row's top %v", b, want, body.Min.Y+band.Max.Y, body.Min.Y+top)
			}
			if strings.Join(b.lines, "|") != strings.Join(hlShown[:want], "|") {
				t.Fatalf("lines %q, want %q (no mark added)", b.lines, hlShown[:want])
			}
			revInsideText(t, r.w.cur.ed, body, p.Y, b)
		})
	}
}

// Guard (promise 1, exact fit): after a fractional scroll that leaves exactly a
// one-line box's height (a row plus its two border lines) between the band's
// bottom and the name's row, the one line is painted, its top on the band's
// bottom; a pixel less and nothing is painted.
func TestZZRevHoverLookGuardExactFitUnderBand(t *testing.T) {
	r, src, band := hlSticky(t)
	ed, body := r.w.cur.ed, r.w.fileRect()
	line, lh := max(1, r.w.th.Space.Divider), r.w.th.RowHeight(r.w.th.Code)
	for _, tc := range []struct {
		extra float32
		want  int
	}{{0, 1}, {-1, 0}} {
		t.Run(fmt.Sprintf("extra_%v", tc.extra), func(t *testing.T) {
			r.w.hoverEnd()
			r.hframe()
			name, top := revUnder(t, r, src, band, 3)
			want := band.Max.Y + lh + 2*line + tc.extra // the row's top wanted
			ed.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: top - want}, Precise: true})
			r.hframe()
			_, band2, ok := ed.StickyBand()
			got, _, _, ok2 := ed.RowInView(strings.Index(src, name))
			if !ok || !ok2 || band2 != band || got != want {
				t.Fatalf("premise: row top %v want %v, band %v (was %v)", got, want, band2, band)
			}
			r.shownAt(r.hlAt(src, name), hlText)
			b, _ := paintBoxAt(r, 2, "HV")
			if tc.want == 0 {
				if b.ok || b.marks != 0 {
					t.Fatalf("a pixel short, painted %+v", b)
				}
			} else if !b.ok || len(b.lines) != 1 || b.box.Min.Y != body.Min.Y+band.Max.Y || b.box.Max.Y != body.Min.Y+got {
				t.Fatalf("exact fit: box %+v, want one line from %v to %v", b, body.Min.Y+band.Max.Y, body.Min.Y+got)
			}
			// back to whole rows for the next case
			ed.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: want - top}, Precise: true})
			r.hframe()
		})
	}
}
