package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Theme.UI preserves Theme.Interface.Italic for every interface font in
// ListStyle (NoteFont, PlaceFont, LaneFont, PathFont, CountFont, ReasonFont,
// ButtonFont). ListStyle.WordsFont constructs a fresh FontSpec with only
// Family, Weight and Size, dropping Interface.Italic.
func TestZZTourWordsInterfaceItalicPreserved(t *testing.T) {
	th := Theme{
		Code:      port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13},
		Interface: port.FontSpec{Family: "Go", Weight: 400, Italic: true},
	}.Resolve()
	st := th.ListStyle()
	if !st.NoteFont.Italic || !st.PlaceFont.Italic {
		t.Fatalf("premise: UI fonts did not preserve Interface.Italic: note=%+v place=%+v", st.NoteFont, st.PlaceFont)
	}
	if !st.WordsFont.Italic {
		t.Fatalf("ListStyle.WordsFont dropped Interface.Italic: got %+v, want Italic=true like PlaceFont %+v", st.WordsFont, st.PlaceFont)
	}
}
