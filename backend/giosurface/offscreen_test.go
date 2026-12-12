package giosurface

import (
	"image"
	"image/color"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

const (
	offW, offH = 420, 300
	lineH      = 21 // 14 px font
)

var testFont = port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}

// newOff builds an editor on an offscreen surface, or skips when this
// machine cannot create a GPU target (CI without a GPU).
func newOff(t *testing.T, text string) (*Offscreen, *view.Editor) {
	t.Helper()
	ed := view.NewEditor(view.NewDocument(text, buffer.Options{}), testFont)
	o, err := NewOffscreen(ed, OffscreenOptions{Width: offW, Height: offH, Scale: 2})
	if err != nil {
		t.Skipf("no offscreen GPU target: %v", err)
	}
	t.Cleanup(o.Release)
	return o, ed
}

func shoot(t *testing.T, o *Offscreen) *image.RGBA {
	t.Helper()
	o.Frame(time.Now())
	img, _, err := o.Render()
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func near(c color.RGBA, want port.Color) bool {
	d := func(a, b uint8) int {
		if a > b {
			return int(a - b)
		}
		return int(b - a)
	}
	return d(c.R, uint8(want>>24)) <= 2 && d(c.G, uint8(want>>16)) <= 2 && d(c.B, uint8(want>>8)) <= 2
}

// diff counts pixels in r that differ by more than rounding noise.
func diff(a, b *image.RGBA, r image.Rectangle) int {
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			p, q := a.RGBAAt(x, y), b.RGBAAt(x, y)
			if !near(p, port.Color(uint32(q.R)<<24|uint32(q.G)<<16|uint32(q.B)<<8)) {
				n++
			}
		}
	}
	return n
}

func numbered(n int) string {
	var sb strings.Builder
	for i := range n {
		sb.WriteString("\tvalue := compute(")
		sb.WriteString(strings.Repeat("x", i%7))
		sb.WriteString(") // row\n")
	}
	return sb.String()
}

// textArea is the device-px rectangle right of the gutter, left of the
// file pane's scrollbar lane (Space.Lane at the test face: its thumb and
// ticks move when the text grows; note 14 step 5) and above the status
// strip.
var textArea = image.Rect(60*2, 0, int(offW-view.Theme{Code: testFont}.Resolve().Space.Lane)*2, (offH-30)*2)

// The headline behaviour, checked in pixels: an agent inserting lines above
// the viewport leaves every text pixel where it was; with anchoring off the
// text jumps.
func TestOffscreenAgentInsertDoesNotMoveText(t *testing.T) {
	o, _ := newOff(t, numbered(400))
	shoot(t, o)
	o.Send(port.ScrollEvent{Delta: port.Point{Y: 200*lineH + 9}})
	before := shoot(t, o)
	o.Send(port.KeyEvent{Key: port.KeyF2})
	after := shoot(t, o)
	// Not exactly zero: the status strip now says who changed the text, the
	// new glyphs change how Gio packs its path atlas, and a few edge pixels
	// of unmoved glyphs come out some levels different (seen: 14 pixels by
	// 4 levels of 255). Text that moved changes tens of thousands.
	//
	// The count follows the theme (R32, measured 2026-11-20 by the theme
	// builder, who raised the bound from 40; stream D to confirm): 30 with
	// the colours before note 14's, 45 with note 14's dark theme (more
	// contrast, so the same edge error is more levels; the strip is in the
	// interface face, whose glyphs pack differently), 55 with the light one,
	// up to 6 levels. Bound 80 (stream D, at stream A's ask): 1.5x the worst
	// measured (dark 45, light 55), so a real rendering regression, which
	// moves thousands of pixels, still fails while theme noise does not.
	if n := diff(before, after, textArea); n > 80 {
		t.Errorf("anchoring on: %d text pixels changed after an insert above the viewport", n)
	}
	o.Send(port.KeyEvent{Key: port.KeyF3}, port.KeyEvent{Key: port.KeyF2})
	if n := diff(after, shoot(t, o), textArea); n < 1000 {
		t.Errorf("anchoring off: only %d pixels changed, expected the text to jump", n)
	}
}

// Line boxes sit on whole device pixels at any scroll offset: scrolling by
// a fraction of a pixel must not re-rasterise (and so blur) the text.
func TestOffscreenFractionalScrollIsPixelSnapped(t *testing.T) {
	o, _ := newOff(t, strings.Repeat("\tthe same line every time {}[]\n", 300))
	shoot(t, o)
	o.Send(port.ScrollEvent{Delta: port.Point{Y: 10 * lineH}})
	a := shoot(t, o)
	o.Send(port.ScrollEvent{Delta: port.Point{Y: lineH + 0.2}}) // 0.4 device px: stays on the grid
	b := shoot(t, o)
	if n := diff(a, b, textArea); n != 0 {
		t.Errorf("a fractional scroll changed %d pixels of identical lines", n)
	}
}

// Selection rectangles: flush with each other across lines, starting at the
// first selected glyph cell, drawn in the selection colour under the text.
func TestOffscreenSelectionPixels(t *testing.T) {
	o, ed := newOff(t, "abcdef\nabcdef\nabcdef\n")
	shoot(t, o)
	o.Send(port.KeyEvent{Key: port.KeyRight}, port.KeyEvent{Key: port.KeyRight},
		port.KeyEvent{Key: port.KeyDown, Mods: port.ModShift}, port.KeyEvent{Key: port.KeyDown, Mods: port.ModShift})
	img := shoot(t, o)
	th := ed.Theme
	g, _ := ed.CaretGeom()    // caret is at line 2, col 2
	charW := float64(g.X) / 9 // gutter is 6 cells, one cell of margin, two columns
	px := func(col, line, dy float64) color.RGBA {
		return img.RGBAAt(int((7+col)*charW*2+1), int(line*lineH*2+dy))
	}
	checks := []struct {
		name      string
		col, line float64
		dy        float64
		want      port.Color
	}{
		{"before the selection start", 1.2, 0, 2, th.Canvas},
		{"first selected cell, top row", 2.05, 0, 0, th.Tints.Selection},
		{"line 0 bottom row", 3.05, 0, 2*lineH - 1, th.Tints.Selection},
		{"line 1 top row (no seam)", 3.05, 1, 0, th.Tints.Selection},
		{"line 1 from column 0", 0.05, 1, 20, th.Tints.Selection},
		{"line break cell of line 1", 6.4, 1, 20, th.Tints.Selection},
		{"past the line break cell", 7.3, 1, 20, th.Canvas},
		{"line 2 up to the caret", 1.2, 2, 2, th.Tints.Selection},
		{"line 2 after the caret", 2.6, 2, 2, th.Canvas},
		{"line 3 untouched", 0.5, 3, 2, th.Canvas},
	}
	for _, c := range checks {
		if got := px(c.col, c.line, c.dy); !near(got, c.want) {
			t.Errorf("%s: pixel %v, want %08x", c.name, got, uint32(c.want))
		}
	}
	// the caret is a bar on the boundary between columns 1 and 2 of line 2
	if got := img.RGBAAt(int(g.X*2), 2*lineH*2+10); !near(got, th.You) {
		t.Errorf("caret pixel %v at x=%v", got, g.X*2)
	}
}

// A space keeps the width of the editor font's cell even when the glyph
// before it came from a fallback font; Gio alone gives it the fallback's.
func TestSpaceAfterFallbackGlyphIsOneCell(t *testing.T) {
	s := newRenderer(false)
	s.setScale(2)
	cell := s.ShapeLine("M", []port.FontRun{{Len: 1, Font: testFont}}).Width
	for _, str := range []string{"日 a", "á b", "😀 x y"} {
		l := s.ShapeLine(str, []port.FontRun{{Len: len(str), Font: testFont}})
		for _, c := range l.Clusters {
			if str[c.Byte] == ' ' && c.Adv != cell {
				t.Errorf("%q: space at byte %d is %v px wide, cell is %v", str, c.Byte, c.Adv, cell)
			}
		}
		last := l.Clusters[len(l.Clusters)-1]
		if last.X+last.Adv != l.Width {
			t.Errorf("%q: width %v does not match last cluster end %v", str, l.Width, last.X+last.Adv)
		}
	}
}

// The offscreen host behaves like a window for the parts the view uses.
func TestOffscreenHost(t *testing.T) {
	o, ed := newOff(t, "one\ntwo\n")
	shoot(t, o)
	if o.Dirty() {
		t.Error("dirty right after a frame")
	}
	if o.WakeAt().IsZero() {
		t.Error("a focused editor should ask for a blink wake-up")
	}
	o.Type("x")
	if !o.Dirty() || line(ed, 0) != "xone" {
		t.Errorf("typing: dirty=%v line=%q", o.Dirty(), line(ed, 0))
	}
	o.Send(port.KeyEvent{Key: port.KeyRune, Rune: 'C', Mods: port.ModCmd})
	if o.Clipboard() != "xone\n" {
		t.Errorf("clipboard %q", o.Clipboard())
	}
	o.Send(port.KeyEvent{Key: port.KeyRune, Rune: 'V', Mods: port.ModCmd})
	ft := o.Frame(time.Now())                                                   // the paste is answered before this frame
	if line(ed, 0) != "xone" || line(ed, 1) != "xone" || line(ed, 2) != "two" { // a line copied whole is pasted as a line
		t.Errorf("paste: %q / %q", line(ed, 0), line(ed, 1))
	}
	if ft.Build <= 0 || ft.Backend <= 0 || ft.Backend > ft.Events+ft.Build {
		t.Errorf("frame times %+v", ft)
	}
	if err := o.Resize(200, 150); err != nil {
		t.Fatal(err)
	}
	if img := shoot(t, o); img.Rect.Dx() != 400 || img.Rect.Dy() != 300 {
		t.Errorf("resized image is %v", img.Rect)
	}
}

func line(ed *view.Editor, i int) string { return strings.Split(ed.Text(), "\n")[i] }

// shade compares two images in r: how many pixels differ at all, and by how
// many levels at most in any channel.
func shade(a, b *image.RGBA, r image.Rectangle) (n, most int) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			p, q := a.RGBAAt(x, y), b.RGBAAt(x, y)
			d := 0
			for _, v := range [3]int{int(p.R) - int(q.R), int(p.G) - int(q.G), int(p.B) - int(q.B)} {
				d = max(d, v, -v)
			}
			if d > 0 {
				n++
			}
			most = max(most, d)
		}
	}
	return n, most
}

// The first review counted 17 text pixels changing between the anchored
// before and after pictures of a Go file, where the report had said none
// move. Both hold, and this pins down how. The view emits the same paint
// list for the text (the view tests compare coordinates exactly). The
// pixels that differ are glyph edges that came out a few levels lighter or
// darker: they appear when the set of glyphs in the frame changes (here the
// status strip gains "last change: agent" and the line numbers change),
// which changes how Gio packs its path atlas. So:
//
//   - a second insert, with the status strip saying the same as before,
//     changes no pixel at all;
//   - the first changes a few, by a few levels of 255;
//   - text that really moves, by one device pixel, changes tens of
//     thousands, by up to most of the range.
//
// The text is a fixed copy of a Go file (it was view/editor.go itself, and
// the test then changed its answer whenever that file was edited: with
// other text the second insert has been seen to change one pixel by one
// level, because the line numbers in the gutter change the glyph set too).
func TestAnchoredInsertChangesShadesNotPositions(t *testing.T) {
	src, err := os.ReadFile("testdata/anchored_insert.go.txt")
	if err != nil {
		t.Skip(err)
	}
	o, _ := newOff(t, string(src))
	shoot(t, o)
	o.Send(port.ScrollEvent{Delta: port.Point{Y: 200*lineH + 9}})
	before := shoot(t, o)
	o.Send(port.KeyEvent{Key: port.KeyF2})
	first := shoot(t, o)
	area := textArea.Dx() * textArea.Dy()
	if n, most := shade(before, first, textArea); n > area/1000 || most > 8 {
		t.Errorf("first insert above: %d pixels differ by up to %d levels", n, most)
	} else {
		t.Logf("first insert above: %d of %d pixels differ, by at most %d of 255 levels", n, area, most)
	}
	o.Send(port.KeyEvent{Key: port.KeyF2})
	second := shoot(t, o)
	if n, most := shade(first, second, textArea); n != 0 {
		t.Errorf("second insert above, same status strip: %d pixels differ by up to %d levels, want none", n, most)
	}
	o.Send(port.ScrollEvent{Delta: port.Point{Y: 0.5}})
	if n, most := shade(second, shoot(t, o), textArea); n < 5000 || most < 100 {
		t.Errorf("one device pixel of scroll changed only %d pixels by up to %d levels: the comparison cannot see movement", n, most)
	}
}
