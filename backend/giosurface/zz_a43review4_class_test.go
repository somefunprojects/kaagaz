package giosurface

import "testing"

// a43 review 4 (affb1a9). Installed families are measured and came out right
// for every one probed on macOS (Menlo, Courier, SF Mono, PT Mono, Helvetica,
// Times, Symbol, emoji...). The name guess (monoName) only matters for a family
// that is not installed, and there it is wrong both ways. Each case below is
// right whether or not the font is installed here: installed, it is measured.

// LOW. Popular code fonts whose names carry none of mono/code/courier/consol/
// menlo/monaco/fixed/terminal. A config naming one on a machine without it
// draws the whole editor in proportional Go, not the Go Mono grid the README
// promises ("a configured code font that is not installed is Go Mono").
func TestZZA43Review4CodeFontNamesWithoutMonoWord(t *testing.T) {
	s := newRenderer(true)
	for _, fam := range []string{"Iosevka", "Hack", "PragmataPro", "Anonymous Pro", "Terminus", "Hasklig", "Input"} {
		if got, want := string(s.chain(fam)), fam+", "+s.goMono; got != want {
			t.Errorf("chain(%q) = %q, want %q", fam, got, want)
		}
	}
}

// LOW. Proportional families whose names contain "code"/"mono"/"terminal"
// as a substring (Google Fonts' Encode Sans and Monoton, Office's Monotype
// Corsiva, Libre Barcode). Not installed, a UI/prose font set to one of them
// draws in Go Mono.
func TestZZA43Review4ProportionalNamesWithMonoSubstring(t *testing.T) {
	s := newRenderer(true)
	for _, fam := range []string{"Encode Sans", "Monotype Corsiva", "Monoton", "Libre Barcode 39", "Codec Pro", "Terminal Grotesque"} {
		if got, want := string(s.chain(fam)), fam+", "+s.goFam; got != want {
			t.Errorf("chain(%q) = %q, want %q", fam, got, want)
		}
	}
}
