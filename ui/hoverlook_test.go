package ui

// The hover's look (hoverpop.go paintHover): the box never covers a sticky
// row (fewer lines when only they fit under it, none painted when not one
// does, the dropped lines unmarked) and stays inside the pane's text area
// (never over the gutter, never over the scrollbar's zone).

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// hlText: seven short lines, so hoverLines keeps six and marks the sixth.
const hlText = "func Helper() HVSIG\nHV2\nHV3\nHV4\nHV5\nHV6\nHV7"

var hlShown = []string{"func Helper() HVSIG", "HV2", "HV3", "HV4", "HV5", "HV6…"}

// hlStickySrc: a function long enough to scroll into, so its head is pinned.
func hlStickySrc() string {
	var sb strings.Builder
	sb.WriteString("package a\n\nfunc StickyOwner() {\n")
	for i := range 60 {
		fmt.Fprintf(&sb, "\t_ = Name%02d\n", i)
	}
	sb.WriteString("}\n")
	return sb.String()
}

// hlSticky opens src scrolled into StickyOwner with its band painted.
func hlSticky(t *testing.T) (*hovRig, string, port.Rect) {
	src := hlStickySrc()
	r := newHovRig(t, map[string]string{"a.go": src})
	r.size = port.Point{X: 900, Y: 500}
	r.hframe()
	ed := r.w.cur.ed
	lh := r.w.th.RowHeight(r.w.th.Code)
	ed.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: 12 * lh}, Precise: true})
	r.until("sticky band", func() bool {
		r.hframe()
		_, _, ok := ed.StickyBand()
		return ok
	})
	_, band, _ := ed.StickyBand()
	if band.Dy() <= 0 {
		t.Fatalf("premise: empty band %v", band)
	}
	return r, src, band
}

// hlAt is a point on the 3rd byte of name, found by CharInView: no caret
// moved, so nothing scrolls.
func (r *hovRig) hlAt(src, name string) port.Point {
	r.t.Helper()
	x, top, ok := r.w.cur.ed.CharInView(strings.Index(src, name) + 2)
	if !ok {
		r.t.Fatalf("no %q in view", name)
	}
	b := r.w.fileRect()
	return port.Point{X: b.Min.X + x + 1, Y: b.Min.Y + top + r.w.th.RowHeight(r.w.th.Code)/2}
}

// hlBoxLines is how many rows the painted box holds (blank rows included).
func (r *hovRig) hlBoxLines(b hpBox) int {
	line := max(1, r.w.th.Space.Divider)
	return int((b.box.Dy()-2*line)/r.w.th.RowHeight(r.w.th.Code) + 0.5)
}

// hlFits: the most whole lines of a box that fit in room (border included).
func (r *hovRig) hlFits(room float32) int {
	line, lh := max(1, r.w.th.Space.Divider), r.w.th.RowHeight(r.w.th.Code)
	n := 0
	for float32(n+1)*lh+2*line <= room+0.01 {
		n++
	}
	return n
}

// 1: the token on the 1st … 8th line under the band: the box's top never
// above the band's bottom, as many lines as fit (at most the six kept), no
// mark added by the shortening, nothing at all with no room; the hover kept
// and nothing asked.
func TestHoverLookUnderTheBand(t *testing.T) {
	r, src, band := hlSticky(t)
	ed, body := r.w.cur.ed, r.w.fileRect()
	lh := r.w.th.RowHeight(r.w.th.Code)
	seen := map[int]bool{}
	for i := range 60 {
		name := fmt.Sprintf("Name%02d", i)
		off := strings.Index(src, name)
		top, _, _, ok := ed.RowInView(off)
		k := int((top-band.Max.Y)/lh + 0.5)
		if !ok || top < band.Max.Y-0.5 || k > 8 || seen[k] || top-band.Max.Y-float32(k)*lh > 0.5 || top-band.Max.Y-float32(k)*lh < -0.5 {
			continue
		}
		seen[k] = true
		t.Run(fmt.Sprintf("line_%d_under", k+1), func(t *testing.T) {
			r.w.hoverEnd()
			r.hframe()
			p := r.hlAt(src, name)
			r.shownAt(p, hlText)
			b, c := paintBoxAt(r, 2, "HV") // takes the answer, then paints
			want := min(len(hlShown), r.hlFits(top-band.Max.Y))
			if want == 0 {
				if b.ok || b.marks != 0 || r.w.hov.drawn {
					t.Fatalf("no room under the band, painted %+v", b)
				}
				if r.w.hov.text != strings.Join(hlShown, "\n") || r.w.hoverShown() == "" {
					t.Fatal("the hover was not kept")
				}
				select {
				case a := <-r.asks:
					t.Fatalf("a new ask %+v", a.q)
				default:
				}
				return
			}
			if !b.ok {
				t.Fatalf("room for %d lines, nothing painted", want)
			}
			if b.box.Min.Y < body.Min.Y+band.Max.Y {
				t.Fatalf("box %v over the band's bottom %v", b.box, body.Min.Y+band.Max.Y)
			}
			if b.box.Max.Y != body.Min.Y+top {
				t.Fatalf("box %v not on the row's top %v", b.box, body.Min.Y+top)
			}
			if got := r.hlBoxLines(b); got != want {
				t.Fatalf("%d lines in the box, want %d", got, want)
			}
			if strings.Join(b.lines, "|") != strings.Join(hlShown[:want], "|") {
				t.Fatalf("lines %q, want %q", b.lines, hlShown[:want])
			}
			for _, g := range c.glyphs {
				if strings.HasPrefix(g.text, "HV7") {
					t.Fatal("a 7th line painted")
				}
			}
		})
	}
	for k := 1; k <= 7; k++ { // the 2nd … 8th line under the band
		if !seen[k] {
			t.Fatalf("premise: no name on the line %d under the band (%v)", k+1, seen)
		}
	}
}

// 1: a line the text's own cut marked keeps its mark when the box is also
// shortened; the line dropped under it is not shown.
func TestHoverLookShortenedKeepsTheTextsMark(t *testing.T) {
	r, src, band := hlSticky(t)
	ed := r.w.cur.ed
	for i := range 60 {
		name := fmt.Sprintf("Name%02d", i)
		top, _, _, ok := ed.RowInView(strings.Index(src, name))
		if !ok || r.hlFits(top-band.Max.Y) != 2 {
			continue
		}
		// line 2 cut by hoverCut (past 400 bytes), line 3 dropped by the band
		long := "HVL" + strings.Repeat("x", 500) + " tail"
		p := r.hlAt(src, name)
		r.shownAt(p, "func Helper() HVSIG\n"+long+"\nHV3")
		b, c := paintBoxAt(r, 2, "HV")
		if !b.ok || r.hlBoxLines(b) != 2 || len(b.lines) != 2 {
			t.Fatalf("box %+v", b)
		}
		if !strings.HasSuffix(b.lines[1], "…") || !strings.HasPrefix(b.lines[1], "HVL") {
			t.Fatalf("the cut line lost its mark: %q", b.lines[1])
		}
		for _, g := range c.glyphs {
			if strings.HasPrefix(g.text, "HV3") {
				t.Fatal("the dropped line was painted")
			}
		}
		return
	}
	t.Fatal("premise: no row with room for two lines under the band")
}

// 1: no band shown: the box is as before (its bottom on the row's top, the
// text at the name's x, as tall as its lines, as wide as its widest).
func TestHoverLookNoBandUnchanged(t *testing.T) {
	r := newHovRig(t, hpFiles())
	if _, _, ok := r.w.cur.ed.StickyBand(); ok {
		t.Fatal("premise: a band at the file's top")
	}
	p := r.on("Helper()", 1)
	r.shownAt(p, hpText)
	b := r.paint()
	body := r.w.fileRect()
	top, x := r.rowOf(r.w.cur.ed, body, strings.Index(hpSrc, "Helper()"))
	th := r.w.th
	line, lh := max(1, th.Space.Divider), th.RowHeight(th.Code)
	pad := th.Space.BoxPad + line
	wide := float32(0)
	for _, l := range hpLines {
		wide = max(wide, r.w.width(l))
	}
	want := port.R(x-pad, top-(float32(len(hpLines))*lh+2*line), x-pad+wide+2*pad, top)
	if !b.ok || b.box != want {
		t.Fatalf("box %v, want %v", b.box, want)
	}
}

// hlRight is where the scrollbar's zone begins on the row at y (view
// coordinates), found by InLane, not by the paint's own TextSpan; the view's
// width when there is no lane.
func hlRight(ed *view.Editor, width, y float32) float32 {
	for x := float32(0); x < width; x++ {
		if ed.InLane(port.Point{X: x, Y: y}) {
			return x
		}
	}
	return width
}

// hlLeft is the text's left edge on the row at y (view coordinates): the
// first x right of the gutter (GutterAt), not the paint's own TextSpan.
func hlLeft(ed *view.Editor, width, y float32) float32 {
	for x := float32(0); x < width; x++ {
		if _, g := ed.GutterAt(port.Point{X: x, Y: y}); !g {
			return x
		}
	}
	return width
}

// 2: the box inside the text area: left of it never the gutter (the x of
// column 0), right of it never the scrollbar's zone, for a gutter of 2 and
// of 5 digits, without a lane, a name at the far left and at the far right,
// and a pane 120 px wide.
func TestHoverLookInsideTheTextArea(t *testing.T) {
	far := "package a\n\n\n\n\nvar (\nHelper = 1\n)\n\nvar " + strings.Repeat("Z", 60) + ", Name = 1, 2\n"
	big := far + strings.Repeat("\n", 10000)
	cases := []struct {
		name, src, needle string
		width             float32
		noLane            bool
		text              string
	}{
		{"far_left", far, "Helper = 1", 900, false, "HVSIG func Helper()"},
		{"far_right", far, "Name =", 600, false, "HVSIG func Name() and a few more words to be wide"},
		{"far_left_5_digits", big, "Helper = 1", 900, false, "HVSIG func Helper()"},
		{"far_right_5_digits", big, "Name =", 600, false, "HVSIG func Name() and a few more words to be wide"},
		{"far_left_no_lane", far, "Helper = 1", 900, true, "HVSIG func Helper()"},
		{"far_right_no_lane", far, "Name =", 600, true, "HVSIG func Name() and a few more words to be wide"},
		{"narrow_120", far, "Helper = 1", 120, false, "HVSIG func Helper() and more " + strings.Repeat("w", 40)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newHovRig(t, map[string]string{"a.go": tc.src})
			r.size = port.Point{X: tc.width, Y: 400}
			ed := r.w.cur.ed
			if tc.noLane {
				ed.NoGutter = true
			}
			r.hframe()
			p := r.on(tc.needle, 1)
			r.shownAt(p, tc.text)
			body := r.w.fileRect()
			b, _ := paintBoxAt(r, 2, "HV") // the first line's start: "HV…" when narrow
			if !b.ok {
				t.Fatalf("nothing painted (body %v)", body)
			}
			x0 := hlLeft(ed, body.Dx(), p.Y-body.Min.Y)
			left := body.Min.X + x0
			if tc.noLane {
				left = body.Min.X // no gutter
			}
			right := body.Min.X + hlRight(ed, body.Dx(), b.box.Max.Y-body.Min.Y-1)
			if !tc.noLane && right >= body.Max.X {
				t.Fatalf("premise: no lane found (body %v)", body)
			}
			if b.box.Min.X < left || b.box.Max.X > right {
				t.Fatalf("box %v outside the text area [%v, %v] (body %v)", b.box, left, right, body)
			}
			switch {
			case strings.HasPrefix(tc.name, "far_right"):
				if b.box.Max.X != right {
					t.Fatalf("box %v not at the text area's right %v", b.box, right)
				}
			case strings.HasPrefix(tc.name, "narrow"):
				if b.box.Dx() != right-left || len(b.lines) != 1 || !strings.HasSuffix(b.lines[0], "…") {
					t.Fatalf("narrow: box %v (area %v wide) lines %q", b.box, right-left, b.lines)
				}
			}
			if strings.HasSuffix(tc.name, "5_digits") {
				r3 := newHovRig(t, map[string]string{"a.go": far})
				r3.size = r.size
				r3.hframe()
				if l3 := hlLeft(r3.w.cur.ed, body.Dx(), p.Y-body.Min.Y); x0 <= l3 {
					tl, _ := ed.TextSpan()
					t.Fatalf("premise: 5-digit gutter %v not wider than 3-digit %v (span left %v, y %v)", x0, l3, tl, p.Y-body.Min.Y)
				}
			}
		})
	}
}
