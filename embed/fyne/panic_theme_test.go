package fyneembed

import (
	"errors"
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/somefunprojects/kaagaz/embed"
)

// panicColor is a host's colour type whose RGBA panics.
type panicColor struct{}

func (panicColor) RGBA() (r, g, b, a uint32) { panic("host colour bug") }

// oddTheme hands back a typed nil and a panicking colour (R100: the
// host's theme never takes the host down; such a colour reads as unset).
type oddTheme struct{ fyne.Theme }

func (o oddTheme) Color(n fyne.ThemeColorName, v fyne.ThemeVariant) color.Color {
	switch n {
	case theme.ColorNameBackground:
		return (*color.NRGBA)(nil)
	case theme.ColorNameForeground:
		return panicColor{}
	}
	return o.Theme.Color(n, v)
}

func TestThemeOddColoursReadAsUnset(t *testing.T) {
	test.NewTempApp(t)
	if c := portColor((*color.NRGBA)(nil)); c != 0 {
		t.Fatalf("typed nil: %08x", uint32(c))
	}
	if c := portColor(panicColor{}); c != 0 {
		t.Fatalf("panicking colour: %08x", uint32(c))
	}
	_ = ThemeFromFyne(oddTheme{theme.DefaultTheme()}, theme.VariantDark)
}

func TestNewRefusesNilWindow(t *testing.T) {
	test.NewTempApp(t)
	var typedNil *nilWin
	for _, w := range []fyne.Window{nil, typedNil} {
		if _, err := New(w, embed.Options{Root: t.TempDir()}, Options{}); !errors.Is(err, ErrNoWindow) {
			t.Fatalf("New(%#v): %v, want ErrNoWindow", w, err)
		}
	}
}

// nilWin is a host's window type, passed as a nil pointer.
type nilWin struct{ fyne.Window }
