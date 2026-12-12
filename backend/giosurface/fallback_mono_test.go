package giosurface

import (
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// The chain's Go face follows the family's class (chain, monospaced): a
// proportional family, installed or not, keeps proportional Go; a
// monospaced one gets Go Mono (zz_a43review3_fallback_test.go).
func TestChainFollowsTheFamilysClass(t *testing.T) {
	a43Darwin(t)
	s := newRenderer(true)
	s.setScale(2)
	cases := map[string]bool{"No Such Sans": false, "No Such Code": true, "Menlo": true}
	if _, err := os.Stat("/System/Library/Fonts/Helvetica.ttc"); err == nil {
		cases["Helvetica"] = false
	}
	for fam, mono := range cases {
		want := s.goFam
		if mono {
			want = s.goMono
		}
		if got := string(s.chain(fam)); got != fam+", "+want {
			t.Errorf("chain(%q) = %q, want second %s", fam, got, want)
		}
	}
	f := port.FontSpec{Family: "No Such Sans", Weight: 400, Size: 14}
	l := s.ShapeLine("im", []port.FontRun{{Len: 2, Font: f}})
	if gg := l.Glyphs.(*gioGlyphs); gg.glyphs[0].Advance == gg.glyphs[1].Advance {
		t.Errorf("a missing proportional family drew on a grid")
	}
}

// fallbackFor counts a rune any Go face has as the chain's; that holds for
// a monospaced chain only if Go Mono has every rune Go has.
func TestGoMonoCoversWhatGoCovers(t *testing.T) {
	var goFace, mono = -1, -1
	fs := goFaces()
	for i, f := range fs {
		switch {
		case f.Font.Typeface == "Go" && f.Font.Weight == 0 && f.Font.Style == 0 && goFace < 0:
			goFace = i
		case f.Font.Typeface == goMonoFamily && f.Font.Weight == 0 && mono < 0:
			mono = i
		}
	}
	if goFace < 0 || mono < 0 {
		t.Fatalf("Go %d, Go Mono %d", goFace, mono)
	}
	gc, mc := fs[goFace].Face.Face().Cmap, fs[mono].Face.Face().Cmap
	it := gc.Iter()
	for it.Next() {
		r, _ := it.Char()
		if _, ok := mc.Lookup(r); !ok {
			t.Errorf("Go has %U, Go Mono lacks it", r)
		}
	}
}
