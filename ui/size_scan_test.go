package ui

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// The frame scan of R78: a surface whose glyphs are as big as the size asked
// for, that records where each run of text was painted and in which clip.

// sizeShaper is a shaper in which the size matters, to the proportions of
// the Go faces: 0.6 em a cluster (two for wide), 0.93 above and 0.22 below.
type sizeShaper struct{}

func (sizeShaper) FontMetrics(f port.FontSpec) port.Metrics {
	return port.Metrics{Ascent: 0.93 * f.Size, Descent: 0.22 * f.Size}
}

func (s sizeShaper) ShapeLine(text string, runs []port.FontRun) *port.ShapedLine {
	var f port.FontSpec
	if len(runs) > 0 {
		f = runs[0].Font
	}
	l := &port.ShapedLine{Text: text, Metrics: s.FontMetrics(f), Glyphs: f}
	x := float32(0)
	for i, r := range text {
		w := 0.6 * f.Size
		switch {
		case unicode.Is(unicode.Mn, r):
			w = 0
		case r >= 0x1100:
			w *= 2
		}
		_, n := utf8.DecodeRuneInString(text[i:])
		l.Clusters = append(l.Clusters, port.Cluster{Byte: int32(i), Len: int32(n), X: x, Adv: w})
		x += w
	}
	l.Width = x
	return l
}

type sizeRun struct {
	text      string
	font      port.FontSpec
	ink, clip port.Rect
}

func (r sizeRun) String() string {
	return fmt.Sprintf("%q %s %v at %v in %v", r.text, r.font.Family, r.font.Size, r.ink, r.clip)
}

type sizeState struct {
	off  port.Point
	clip port.Rect
}

type sizeCanvas struct {
	sizeState
	stack   []sizeState
	runs    []sizeRun
	filled  port.Color // the filled buttons' colour
	buttons []sizeRun
}

func (c *sizeCanvas) Fill(port.Rect, port.Color) {}
func (c *sizeCanvas) FillPath(p []port.Point, col port.Color) {
	if col != c.filled || len(p) != 36 { // a rounded box (view: rrect)
		return
	}
	lo, hi := p[0], p[0]
	for _, q := range p {
		lo = port.Point{X: min(lo.X, q.X), Y: min(lo.Y, q.Y)}
		hi = port.Point{X: max(hi.X, q.X), Y: max(hi.Y, q.Y)}
	}
	c.buttons = append(c.buttons, sizeRun{text: "a button", clip: c.clip, ink: offset(port.Rect{Min: lo, Max: hi}, c.off)})
}
func (c *sizeCanvas) PushClip(r port.Rect) {
	c.stack = append(c.stack, c.sizeState)
	r = offset(r, c.off)
	c.clip = port.R(max(c.clip.Min.X, r.Min.X), max(c.clip.Min.Y, r.Min.Y), min(c.clip.Max.X, r.Max.X), min(c.clip.Max.Y, r.Max.Y))
}
func (c *sizeCanvas) PushTransform(a port.Affine) {
	c.stack = append(c.stack, c.sizeState)
	c.off.X, c.off.Y = c.off.X+a.C, c.off.Y+a.F
}
func (c *sizeCanvas) Pop() {
	c.sizeState, c.stack = c.stack[len(c.stack)-1], c.stack[:len(c.stack)-1]
}
func (c *sizeCanvas) Glyphs(l *port.ShapedLine, from, to int, o port.Point, _ port.Color) {
	f, ok := l.Glyphs.(port.FontSpec)
	if !ok {
		c.runs = append(c.runs, sizeRun{text: "shaped by another surface: " + l.Text})
		return
	}
	x0, x1, found := float32(0), float32(0), false
	for _, k := range l.Clusters {
		a, z := int(k.Byte), int(k.Byte+k.Len)
		if a < from || a >= to || strings.TrimSpace(l.Text[a:z]) == "" {
			continue // blanks paint nothing
		}
		if !found {
			x0, found = k.X, true
		}
		x1 = k.X + k.Adv
	}
	if found {
		x, y := o.X+c.off.X, o.Y+c.off.Y
		c.runs = append(c.runs, sizeRun{text: l.Text[from:to], font: f, clip: c.clip,
			ink: port.R(x+x0, y-0.93*f.Size, x+x1, y+0.22*f.Size)})
	}
}

func (r sizeRun) visible() port.Rect { return intersect(r.ink, r.clip) }

// sizeRig drives a workspace on that surface.
type sizeRig struct {
	t     testing.TB
	w     *Workspace
	h     *testHost
	size  port.Point
	scale float32
	runs  []sizeRun
	btns  []sizeRun
}

func newSizeRig(t testing.TB, w *Workspace) *sizeRig {
	r := &sizeRig{t: t, w: w, h: &testHost{}, size: port.Point{X: 1280, Y: 900}, scale: 2}
	w.SetWake(func() {})
	r.frame()
	return r
}

func (r *sizeRig) frame() {
	c := &sizeCanvas{sizeState: sizeState{clip: port.R(0, 0, r.size.X, r.size.Y)}, filled: r.w.th.You}
	r.w.Frame(r.h, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: r.scale}, c, sizeShaper{})
	if len(c.stack) != 0 {
		r.t.Fatalf("a frame left %d clips or transforms open", len(c.stack))
	}
	r.runs, r.btns = c.runs, c.buttons
}

func (r *sizeRig) settle() {
	r.t.Helper()
	for end, i := time.Now().Add(20*time.Second), 0; ; i++ {
		r.frame()
		if !r.w.Busy() && i > 1 {
			r.frame()
			return
		}
		if time.Now().After(end) {
			r.t.Fatalf("the workspace did not come to rest: %q", r.w.Message())
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (r *sizeRig) play(steps []Step) {
	r.t.Helper()
	r.w.Play(steps, 0)
	for end := time.Now().Add(90 * time.Second); ; {
		r.frame()
		if done, err := r.w.ScriptState(); done {
			if err != nil {
				r.t.Fatal(err)
			}
			return
		}
		if time.Now().After(end) {
			r.t.Fatal("the script did not end")
		}
		time.Sleep(time.Millisecond)
	}
}

func (r *sizeRig) driver() *Driver { return &Driver{W: r.w, H: r.h} }

// zoomTo presses cmd-= or cmd-- until the code is size px.
func (r *sizeRig) zoomTo(size float32) {
	r.t.Helper()
	for range 40 {
		switch now := r.w.Theme().Code.Size; {
		case now < size:
			r.driver().Chord('=', 0)
		case now > size:
			r.driver().Chord('-', 0)
		default:
			r.frame()
			r.frame()
			return
		}
		r.frame()
	}
	r.t.Fatalf("the keys did not bring the code to %v px: it is %v", size, r.w.Theme().Code.Size)
}

func near(a, b float32) bool { return math.Abs(float64(a-b)) < 0.02 }

// checkSizes: every run of text is of a token's size at code size, the one
// the token is for where the region has one.
func (r *sizeRig) checkSizes(what string, size float32) {
	r.t.Helper()
	if len(r.runs) == 0 {
		r.t.Fatalf("%s at %v: nothing painted", what, size)
	}
	ui, small, micro, head := size, size*12/13, size*11/13, size*15/13
	l := &r.w.lay
	for _, run := range r.runs {
		v, ok := run.visible(), false
		if v.Dx() <= 0 || v.Dy() <= 0 {
			v = run.clip // scrolled out: judged by where it was clipped
		}
		if v.Dx() <= 0 || v.Dy() <= 0 {
			continue
		}
		mid := port.Point{X: (v.Min.X + v.Max.X) / 2, Y: (v.Min.Y + v.Max.Y) / 2}
		s := run.font.Size
		switch {
		case run.font.Family == "Go Mono":
			ok = near(s, size)
		case run.font.Family != "Go":
		case run.text == "?":
			ok = near(s, micro)
		case r.w.dropdown.open() && in(l.dropR, mid):
			ok = near(s, ui)
		case in(l.hint, mid), in(l.lanes, mid), in(l.tray, mid), in(l.strips[0].tabs, mid), in(l.strips[1].tabs, mid): // the tab strips (R82)
			ok = near(s, small)
		case in(r.w.fileTitleRect(), mid), in(r.w.reviewTitleRect(), mid):
			ok = near(s, ui) || near(s, small)
		case in(r.w.fileRect(), mid): // the boxes' heads: code is the code face
			ok = near(s, small)
		case in(r.w.reviewRect(), mid):
			ok = near(s, ui) || near(s, small) || near(s, head)
		}
		if !ok {
			r.t.Errorf("%s at %v: %v is not of its token", what, size, run)
		}
	}
}

// checkRoom: no glyph is cut but by the edge its row scrolls past, and no
// two runs stand on each other.
func (r *sizeRig) checkRoom(what string) {
	r.t.Helper()
	l := &r.w.lay
	edge := func(y float32) bool {
		edges := []float32{r.w.fileRect().Min.Y, r.w.fileRect().Max.Y, r.w.reviewRect().Min.Y, r.w.reviewRect().Max.Y, l.comp.Min.Y, l.comp.Max.Y}
		if r.w.dropdown.open() {
			edges = append(edges, l.dropRows.Min.Y, l.dropRows.Max.Y)
		}
		if r.w.cur != nil { // rows scroll under the sticky header too (view/sticky.go)
			if _, br, ok := r.w.cur.ed.StickyBand(); ok {
				edges = append(edges, r.w.fileRect().Min.Y+br.Max.Y)
			}
		}
		if rl := r.w.ReviewList(); rl != nil { // and under the review's pinned headers (view/listpin.go)
			for _, pin := range []func() (view.ItemID, port.Rect, bool){rl.PinnedHead, rl.PinnedCard} {
				if _, pr, ok := pin(); ok {
					edges = append(edges, r.w.reviewRect().Min.Y+pr.Max.Y)
				}
			}
		}
		return slices.ContainsFunc(edges, func(e float32) bool { return math.Abs(float64(e-y)) < 1.01 })
	}
	const eps = 0.75
	for _, b := range r.btns {
		if b.visible().Dy() <= 0 {
			continue
		}
		if b.ink.Min.Y < b.clip.Min.Y-eps && !edge(b.clip.Min.Y) || b.ink.Max.Y > b.clip.Max.Y+eps && !edge(b.clip.Max.Y) {
			r.t.Errorf("%s: %v is cut top or bottom", what, b)
		}
	}
	var seen []sizeRun
	for _, run := range r.runs {
		v := run.visible()
		if run.clip.Dx() <= 0 {
			continue // no column at all: a view with no gutter hands its numbers to an empty clip
		}
		if v.Dx() <= 0 || v.Dy() <= 0 {
			// scrolled out, or a label that found no room and was not cut
			if run.ink.Max.Y <= run.clip.Min.Y || run.ink.Min.Y >= run.clip.Max.Y {
				continue
			}
			r.t.Errorf("%s: %v is painted where none of it shows", what, run)
			continue
		}
		if run.ink.Min.X < run.clip.Min.X-eps || run.ink.Max.X > run.clip.Max.X+eps {
			r.t.Errorf("%s: %v is cut at the side", what, run)
		}
		if run.ink.Min.Y < run.clip.Min.Y-eps && !edge(run.clip.Min.Y) || run.ink.Max.Y > run.clip.Max.Y+eps && !edge(run.clip.Max.Y) {
			r.t.Errorf("%s: %v is cut top or bottom", what, run)
		}
		seen = append(seen, run)
	}
	drop := func(v port.Rect) bool { // painted over what is under it
		return r.w.dropdown.open() && intersect(v, l.dropR).Dx() > 0
	}
	for i, a := range seen {
		va := a.visible()
		for _, b := range seen[i+1:] {
			vb := b.visible()
			if min(va.Max.X, vb.Max.X)-max(va.Min.X, vb.Min.X) <= eps || min(va.Max.Y, vb.Max.Y)-max(va.Min.Y, vb.Min.Y) <= eps {
				continue
			}
			if drop(va) && drop(vb) && a.clip != b.clip {
				continue
			}
			r.t.Errorf("%s: %v overlaps %v", what, a, b)
		}
	}
}

func (r *sizeRig) painted(text string) bool {
	return slices.ContainsFunc(r.runs, func(x sizeRun) bool { return strings.Contains(x.text, text) })
}

var _ port.Shaper = sizeShaper{}
