//go:build darwin || cgo

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
)

// R78 with the real faces, and dt's two windows.

func TestBareTakesTheSizeKeys(t *testing.T) {
	ed := view.NewEditor(view.NewDocument("naïve 中文\nline two\n", buffer.Options{}), port.FontSpec{Family: "Go Mono", Weight: 400, Size: 18})
	defer ed.Close()
	b := newBare(ed)
	if _, ok := any(b).(port.Wakeable); !ok {
		t.Fatal("-bare lost its wake")
	}
	o, err := giosurface.NewOffscreen(b, giosurface.OffscreenOptions{Width: 700, Height: 400, Scale: 2})
	if err != nil {
		t.Skip("no offscreen surface:", err)
	}
	defer o.Release()
	o.Frame(time.Now())
	press := func(r rune) {
		o.Send(port.Stroke{Key: port.KeyRune, Rune: r, Mods: port.ModCmd})
	}
	want := func(what string, size float32) {
		t.Helper()
		o.Frame(time.Now())
		if ed.Font.Size != size || ed.UIFont.Size != size*11/13 {
			t.Fatalf("%s: code %v, status %v; want %v", what, ed.Font.Size, ed.UIFont.Size, size)
		}
	}
	want("start", 18)
	press('=')
	press('=')
	want("cmd-= twice before a frame", 20)
	for range 30 {
		press('-')
	}
	want("cmd-- held", 10)
	press('0')
	want("cmd-0", 18)
	if ed.Text() != "naïve 中文\nline two\n" {
		t.Fatal("a size key typed")
	}
}

type realCanvas struct {
	port.Canvas
	off   port.Point
	clip  port.Rect
	stack []realState
	fonts map[*port.ShapedLine]port.FontSpec
	check func(l *port.ShapedLine, f port.FontSpec, at port.Point, clip port.Rect)
}

type realState struct {
	off  port.Point
	clip port.Rect
}

func (c *realCanvas) PushClip(r port.Rect) {
	c.stack = append(c.stack, realState{c.off, c.clip})
	c.clip = port.R(max(c.clip.Min.X, r.Min.X+c.off.X), max(c.clip.Min.Y, r.Min.Y+c.off.Y), min(c.clip.Max.X, r.Max.X+c.off.X), min(c.clip.Max.Y, r.Max.Y+c.off.Y))
	c.Canvas.PushClip(r)
}

func (c *realCanvas) PushTransform(a port.Affine) {
	c.stack = append(c.stack, realState{c.off, c.clip})
	c.off.X, c.off.Y = c.off.X+a.C, c.off.Y+a.F
	c.Canvas.PushTransform(a)
}

func (c *realCanvas) Pop() {
	s := c.stack[len(c.stack)-1]
	c.off, c.clip, c.stack = s.off, s.clip, c.stack[:len(c.stack)-1]
	c.Canvas.Pop()
}

func (c *realCanvas) Glyphs(l *port.ShapedLine, from, to int, o port.Point, col port.Color) {
	if from == 0 && to == len(l.Text) {
		c.check(l, c.fonts[l], port.Point{X: o.X + c.off.X, Y: o.Y + c.off.Y}, c.clip)
	}
	c.Canvas.Glyphs(l, from, to, o, col)
}

type realShaper struct {
	port.Shaper
	fonts map[*port.ShapedLine]port.FontSpec
}

func (s *realShaper) ShapeLine(text string, runs []port.FontRun) *port.ShapedLine {
	l := s.Shaper.ShapeLine(text, runs)
	if len(runs) > 0 {
		s.fonts[l] = runs[0].Font
	}
	return l
}

// checked is a client whose frames are checked as they are recorded.
type checked struct {
	port.Client
	t      *testing.T
	size   float32
	fonts  map[*port.ShapedLine]port.FontSpec
	shaper *realShaper
	seen   int
}

func (k *checked) Frame(h port.Host, f port.FrameInfo, c port.Canvas, s port.Shaper) {
	rc := &realCanvas{Canvas: c, fonts: k.fonts, clip: port.R(0, 0, f.Size.X, f.Size.Y)}
	rc.check = func(l *port.ShapedLine, font port.FontSpec, at port.Point, clip port.Rect) {
		if font.Family != "Go" || l.Text == "" || at.Y > f.Size.Y*0.7 && clip.Max.Y < f.Size.Y-1 {
			return // code scrolls; the middle's last rows are cut by their pane's edge
		}
		k.seen++
		ok := false
		for _, step := range []float32{13, 12, 11, 15} {
			if d := font.Size - k.size*step/13; d < 0.02 && d > -0.02 {
				ok = true
			}
		}
		if !ok {
			k.t.Errorf("at %v %q is %v px", k.size, l.Text, font.Size)
		}
		if at.X+l.Width > clip.Max.X+1 {
			k.t.Errorf("at %v %q is cut at the side: %v wide at %v in %v", k.size, l.Text, l.Width, at.X, clip)
		}
		m := s.FontMetrics(font)
		if at.Y-m.Ascent < clip.Min.Y-1 || at.Y+m.Descent > clip.Max.Y+1 {
			k.t.Errorf("at %v %q is cut top or bottom: %v+%v at %v in %v", k.size, l.Text, m.Ascent, m.Descent, at.Y, clip)
		}
	}
	if k.shaper == nil { // one shaper, as a window has
		k.shaper = &realShaper{s, k.fonts}
	}
	k.Client.Frame(h, f, rc, k.shaper)
}

func TestRealFacesFitAtEverySize(t *testing.T) {
	for _, win := range []port.Point{{X: 1280, Y: 1800}, {X: 800, Y: 1800}, {X: 320, Y: 1800}} {
		for _, scale := range []float32{1, 2} {
			dir := t.TempDir()
			root := filepath.Join(dir, "ws")
			if _, err := ui.NewScratchWorkspace(root, ui.ScratchFiles("")); err != nil {
				t.Fatal(err)
			}
			l, err := ui.OpenLoop(ui.LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: ui.Sample,
				Font: port.FontSpec{Family: "Go Mono", Weight: 400, Size: 10}, ManualAgent: true, Strict: true})
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			p := filepath.Join(root, filepath.FromSlash(ui.Sample))
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, append(data, "\n// naïve 中文, edited.\n"...), 0o644); err != nil {
				t.Fatal(err)
			}
			k := &checked{Client: l.W, t: t, size: 10, fonts: map[*port.ShapedLine]port.FontSpec{}}
			o, err := giosurface.NewOffscreen(k, giosurface.OffscreenOptions{Width: win.X, Height: win.Y, Scale: scale})
			if err != nil {
				t.Skip("no offscreen surface:", err)
			}
			defer o.Release()
			if win.X < 400 { // one pane at a time at large text: the review's
				o.Send(port.Stroke{Key: port.KeyRune, Rune: '2', Mods: port.ModCmd})
			}
			for end := time.Now().Add(20 * time.Second); len(l.W.ReviewItems()) == 0 || l.W.Busy(); time.Sleep(5 * time.Millisecond) {
				o.Frame(time.Now())
				if time.Now().After(end) {
					t.Fatal("no review")
				}
			}
			for k.size = 10; k.size <= 32; k.size++ {
				if k.size > 10 {
					o.Send(port.Stroke{Key: port.KeyRune, Rune: '=', Mods: port.ModCmd})
				}
				k.seen = 0
				o.Frame(time.Now())
				o.Frame(time.Now())
				if k.seen < 5 {
					t.Fatalf("at %v only %d labels were checked", k.size, k.seen)
				}
				if t.Failed() {
					t.Fatalf("at %v in %v, scale %v", k.size, win, scale)
				}
			}
		}
	}
}
