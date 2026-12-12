package fyneembed

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/port"
)

// bigText is a theme with its own text size.
type bigText struct{ fyne.Theme }

func (b bigText) Size(n fyne.ThemeSizeName) float32 {
	if n == theme.SizeNameText {
		return 17
	}
	return b.Theme.Size(n)
}

// Fonts and sizes come from the host (R47(4)): ThemeFromFyne passes Fyne's
// text size to the code and interface roles, and its monospace font as the
// code face's bytes, which the backend takes.
func TestThemeFromFynePassesFontAndSize(t *testing.T) {
	test.NewTempApp(t)
	for _, th := range []fyne.Theme{theme.DefaultTheme(), bigText{theme.DefaultTheme()}} {
		l := ThemeFromFyne(th, theme.VariantDark)
		size := th.Size(theme.SizeNameText)
		if l.Code.Size != size || l.Interface.Size != size {
			t.Errorf("sizes: code %v, interface %v, want Fyne's %v", l.Code.Size, l.Interface.Size, size)
		}
		mono := th.Font(fyne.TextStyle{Monospace: true})
		if l.CodeFont != string(mono.Content()) || !strings.HasPrefix(l.Code.Family, "fyne: ") {
			t.Fatalf("code face %q (%d bytes): not Fyne's monospace font %s", l.Code.Family, len(l.CodeFont), mono.Name())
		}
		if err := giosurface.CheckFont(port.FontFile{Family: l.Code.Family, Data: l.CodeFont}); err != nil {
			t.Errorf("the backend refuses Fyne's monospace font: %v", err)
		}
		if l.InterfaceFont != "" || l.Interface.Family != "" {
			t.Errorf("interface face set: %+v", l.Interface)
		}
		if r := l.Resolve(); r.Code.Family != l.Code.Family || r.CodeFont != l.CodeFont {
			t.Errorf("Resolve changed the host's code face to %q", r.Code.Family)
		}
	}
}
