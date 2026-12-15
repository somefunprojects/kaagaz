package ui

import (
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
)

// A headless surface: a monospace shaper, a canvas that only checks that
// clips and transforms are closed, and a host that counts.

type testShaper struct{ W float32 }

func (f testShaper) FontMetrics(port.FontSpec) port.Metrics {
	return port.Metrics{Ascent: 10, Descent: 3}
}

func (f testShaper) ShapeLine(s string, _ []port.FontRun) *port.ShapedLine {
	l := &port.ShapedLine{Text: s, Metrics: f.FontMetrics(port.FontSpec{})}
	x := float32(0)
	for i, r := range s {
		w := f.W
		if r >= 0x1100 && r != '…' { // wide, as CJK is; the ellipsis (U+2026) is one cell in every face
			w *= 2
		}
		l.Clusters = append(l.Clusters, port.Cluster{Byte: int32(i), Len: int32(utf8.RuneLen(r)), X: x, Adv: w})
		x += w
	}
	l.Width = x
	return l
}

type testCanvas struct {
	depth, fills, glyphs int
	texts                []string // with keep: every string painted this frame
	keep                 bool
}

func (c *testCanvas) Fill(port.Rect, port.Color)        { c.fills++ }
func (c *testCanvas) FillPath([]port.Point, port.Color) {}
func (c *testCanvas) Glyphs(l *port.ShapedLine, from, to int, _ port.Point, _ port.Color) {
	c.glyphs++
	if c.keep && from >= 0 && to <= len(l.Text) && from <= to {
		c.texts = append(c.texts, l.Text[from:to])
	}
}
func (c *testCanvas) PushClip(port.Rect)        { c.depth++ }
func (c *testCanvas) PushTransform(port.Affine) { c.depth++ }
func (c *testCanvas) Pop()                      { c.depth-- }

type testHost struct {
	clip   string
	paste  int
	cursor port.Cursor // the pointer's shape last set
}

func (h *testHost) Invalidate()             {}
func (h *testHost) InvalidateAt(time.Time)  {}
func (h *testHost) WriteClipboard(s string) { h.clip = s }
func (h *testHost) RequestPaste()           { h.paste++ }
func (h *testHost) SetCursor(c port.Cursor) { h.cursor = c }
func (h *testHost) RequestFocus()           {}

// surface drives a workspace without a window.
type surface struct {
	t    testing.TB
	w    *Workspace
	h    *testHost
	c    *testCanvas
	size port.Point
	// sidesOff: no side-accessor check (checkSides) on this surface
	sidesOff bool
}

func newSurface(t testing.TB, w *Workspace) *surface {
	s := &surface{t: t, w: w, h: &testHost{}, c: &testCanvas{}, size: port.Point{X: 1100, Y: 1400}}
	w.SetWake(func() {})
	s.frame()
	return s
}

func (s *surface) frame() {
	checkSides(s, "the event before this frame")
	s.c.texts = s.c.texts[:0]
	s.w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: 2}, s.c, testShaper{W: 8})
	if s.c.depth != 0 {
		s.t.Fatalf("a frame left %d clips or transforms open", s.c.depth)
	}
	s.w.TextInput().Selection() // the frame's report to the input method, as giosurface's syncIME
	checkSides(s, "a frame")
}

func (s *surface) driver() *Driver { return &Driver{W: s.w, H: s.h} }

// settle runs frames until nothing is in flight: the last two frames, and at
// least four in all, end with the workspace not busy.
func (s *surface) settle() {
	s.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	quiet := 0
	for i := 0; ; i++ {
		s.frame()
		quiet++
		if s.w.Busy() {
			quiet = 0
		}
		if quiet >= 2 && i > 2 {
			return
		}
		if time.Now().After(deadline) {
			w := s.w
			s.t.Fatalf("the workspace did not come to rest: blame %v (running %v), marks %v, review loading %v, git %v, %+v, %q",
				w.blameBusy(), w.blame.running, w.MarksSettling(), w.rv.loading, w.rv.git.running, w.Summary(), w.Message())
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// play runs a script to its end.
func (s *surface) play(steps []Step) {
	s.t.Helper()
	s.w.Play(steps, 0)
	deadline := time.Now().Add(90 * time.Second)
	for {
		s.frame()
		if done, err := s.w.ScriptState(); done {
			if err != nil {
				s.t.Fatal(err)
			}
			return
		}
		if time.Now().After(deadline) {
			s.t.Fatal("the script did not end")
		}
		time.Sleep(time.Millisecond)
	}
}
