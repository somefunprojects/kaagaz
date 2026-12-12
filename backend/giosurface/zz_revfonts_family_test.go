package giosurface

import (
	"testing"

	"golang.org/x/image/font/gofont/gomonoitalic"
	"golang.org/x/image/font/gofont/goregular"

	"github.com/somefunprojects/kaagaz/port"
)

// Two host families whose names differ only in case ("Code" for the code
// face, "code" for the interface's, say) are two families to LoadFont
// (two map keys, and view.Theme.LoadFonts' same-family guard compares
// names exactly), but Gio matches family names without regard to case:
// text asked in one is drawn from the other's bytes. A host face must be
// used where it is named: "Case" (Go Mono Italic, monospaced) must shape
// "iiii" as wide as it does when it is the only host face, not in the
// proportional Go Regular registered under "case".
func TestZZRevfontsCaseVariantFamiliesStayApart(t *testing.T) {
	for _, sys := range []bool{false, true} {
		width := func(s *renderer) float32 {
			l := s.ShapeLine("iiii", []port.FontRun{{Len: 4, Font: port.FontSpec{Family: "Case", Size: 13}}})
			return l.Width
		}
		alone := newRenderer(sys)
		alone.setScale(2)
		if err := alone.LoadFont(port.FontFile{Family: "Case", Data: string(gomonoitalic.TTF)}); err != nil {
			t.Fatal(err)
		}
		want := width(alone)

		s := newRenderer(sys)
		s.setScale(2)
		if err := s.LoadFont(port.FontFile{Family: "Case", Data: string(gomonoitalic.TTF)}); err != nil {
			t.Fatal(err)
		}
		if err := s.LoadFont(port.FontFile{Family: "case", Data: string(goregular.TTF)}); err != nil {
			t.Fatal(err)
		}
		if got := width(s); got != want {
			t.Errorf("system fonts %v: %q in family \"Case\" is %v wide, %v when \"Case\" is the only host face: drawn from the bytes of \"case\"",
				sys, "iiii", got, want)
		}
	}
}
