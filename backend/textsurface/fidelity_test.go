package textsurface_test

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
)

// faceDump paints "some text" in face f and colour col on the plain
// background, with Go Mono and Helvetica Neue as the expected families.
func faceDump(f port.FontSpec, col port.Color) string {
	pal := textsurface.PaletteOf(map[port.Color]string{rigBg: "bg"}, "Go Mono", "Helvetica Neue")
	sf := textsurface.New(painter{func(c port.Canvas, s port.Shaper) {
		c.Fill(port.R(0, 0, 240, 84), rigBg)
		l := s.ShapeLine("some text", []port.FontRun{{Len: 9, Font: f}})
		c.Glyphs(l, 0, 9, port.Point{X: 8, Y: 21 + l.Metrics.Ascent}, col)
	}}, textsurface.Options{Cols: 30, Rows: 4, Palette: pal})
	sf.Frame(time.Now())
	return sf.Dump()
}

// What a frame says of fonts and contrast, and what it leaves out so that
// goldens do not change for a retouch.
func TestFaceAndFaintInTheLegend(t *testing.T) {
	base := port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}
	plain := faceDump(base, rigText)
	if strings.Contains(plain, "face:") || strings.Contains(plain, "faint:") {
		t.Fatalf("plain text has a face or faint item:\n%s", plain)
	}
	// harmless: another expected family, semibold, a size within half of
	// the base's, a colour retouch that stays readable
	for name, f := range map[string]port.FontSpec{
		"ui family": {Family: "Helvetica Neue", Weight: 400, Size: 14},
		"semibold":  {Family: "Go Mono", Weight: 600, Size: 14},
		"12 px":     {Family: "Go Mono", Weight: 400, Size: 12},
		"17 px":     {Family: "Go Mono", Weight: 400, Size: 17},
	} {
		if got := faceDump(f, rigText); got != plain {
			t.Errorf("%s changed the frame:\n%s", name, got)
		}
	}
	if got := faceDump(base, 0xc8cbd2ff); got != plain {
		t.Errorf("a retouched text colour changed the frame:\n%s", got)
	}
	// visible: each says what it is
	for want, f := range map[string]port.FontSpec{
		"01 face:bold 1-9\n":                    {Family: "Go Mono", Weight: 700, Size: 14},
		"01 face:italic 1-9\n":                  {Family: "Go Mono", Weight: 400, Italic: true, Size: 14},
		"01 face:Zapfino 1-9\n":                 {Family: "Zapfino", Weight: 400, Size: 14},
		"01 face:small 1-9\n":                   {Family: "Go Mono", Weight: 400, Size: 7},
		"01 face:Zapfino,bold,italic,x3 1-27\n": {Family: "Zapfino", Weight: 900, Italic: true, Size: 42},
		"01 face:Comic_Sans,light,x2 1-18\n":    {Family: "Comic Sans", Weight: 300, Size: 28},
	} {
		if got := faceDump(f, rigText); !strings.Contains(got, want) {
			t.Errorf("%+v: want %q in\n%s", f, want, got)
		}
	}
	// three times the size takes three times the room
	if got := faceDump(port.FontSpec{Family: "Go Mono", Size: 42}, rigText); !strings.HasPrefix(got, "\n s  o  m  e     t  e  x  t\n") {
		t.Errorf("42 px text:\n%s", got)
	}
	for want, col := range map[string]port.Color{
		"01 faint:bg 1-4  faint:bg 6-9\n": rigBg,      // the background's colour
		"01 faint:#2a2b2e 1-4":            0x2a2b2eff, // nearly
		"01 faint:#d7dae020 1-4":          0xd7dae020, // the text colour, almost transparent
	} {
		if got := faceDump(base, col); !strings.Contains(got, want) {
			t.Errorf("text in #%08x: want %q in\n%s", uint32(col), want, got)
		}
	}
}
