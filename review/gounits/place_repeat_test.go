package gounits

import (
	"testing"
	"unicode/utf8"
)

// A grouped declaration names its repeat as a one-name one does ("var
// _#2"), and a cut first name ends in "…" before the count, as the item
// head and kgz review places show it.
func TestPlaceRepeatAndCut(t *testing.T) {
	for keys, want := range map[string]string{
		"var _,_":   "var _, _",
		"var _,_#2": "var _, _#2",
		"const LongFirstConstName00,B,C,D,E,F,G,H,I,J,K,L,M,N,O,P,Q,R,S,T,U,V,W,X,Y,Z,A1,A2,A3,A4": "const LongFirstConstName… 30 names",
	} {
		got := Place([]string{keys})
		if got != want {
			t.Errorf("Place(%q) = %q, want %q", keys, got, want)
		}
		if utf8.RuneCountInString(got) > MaxPlace {
			t.Errorf("Place(%q) = %q: over %d runes", keys, got, MaxPlace)
		}
	}
}
