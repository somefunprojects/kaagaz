package giosurface

import (
	"os"
	"runtime"
	"strings"
	"testing"

	fontapi "github.com/go-text/typesetting/font"
	"golang.org/x/image/font/gofont/gomonoitalic"
	"golang.org/x/image/font/gofont/goregular"

	"github.com/somefunprojects/kaagaz/port"
)

// A host face (port.FontLoader) for the tests: Go Mono Italic's bytes under
// a family of the host's own, so FaceAt can tell it from the Go Mono the
// backend ships.
var hostMono = port.FontFile{Family: "Host Mono", Data: string(gomonoitalic.TTF)}

// Bytes that are no font are refused with the reason, never a panic, and
// leave nothing registered; a good file of the same family registered
// before is dropped (the family falls back), and text in the family still
// shapes.
func TestLoadFontRefusesBadBytes(t *testing.T) {
	trunc := goregular.TTF[:2000]
	head := append([]byte(nil), goregular.TTF[:12]...) // a table directory naming tables that are not there
	cases := []struct {
		name string
		data []byte
		why  string
	}{
		{"empty", nil, "empty"},
		{"text", []byte("this is not a font, it is a sentence about one"), "not a TrueType or OpenType font"},
		{"truncated", trunc, ""},
		{"header only", head, ""},
		{"huge", make([]byte, maxFontFile+1), "over the"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newRenderer(false)
			s.setScale(2)
			if err := s.LoadFont(hostMono); err != nil {
				t.Fatal(err)
			}
			err := s.LoadFont(port.FontFile{Family: "Host Mono", Data: string(c.data)})
			if err == nil {
				t.Fatalf("bad bytes taken")
			}
			if !strings.Contains(err.Error(), `"Host Mono"`) || !strings.Contains(err.Error(), c.why) {
				t.Errorf("error %q does not name the family and the reason (%q)", err, c.why)
			}
			if _, ok := s.host["Host Mono"]; ok {
				t.Errorf("the family kept a face after bad bytes")
			}
			l := s.ShapeLine("abc", []port.FontRun{{Len: 3, Font: port.FontSpec{Family: "Host Mono", Size: 13}}})
			if l.Width <= 0 {
				t.Errorf("text in a refused family does not shape: width %v", l.Width)
			}
			if f := s.FaceAt(l, 0); f.Source == port.FaceHost {
				t.Errorf("drawn from the dropped host face: %+v", f)
			}
		})
	}
	if err := newRenderer(false).LoadFont(port.FontFile{Data: string(gomonoitalic.TTF)}); err == nil {
		t.Errorf("a file with no family name was taken")
	}
}

// The glyph id's top 16 bits are the index of the face in the shaper's
// collection (Gio v0.10.3, text/shaper.go newGlyphID): FaceAt reads them.
// A Gio that packs ids otherwise fails here.
func TestFaceAtPinsGioGlyphID(t *testing.T) {
	s := newRenderer(false)
	s.setScale(2)
	for _, fam := range []string{"Go Mono", "Go"} {
		l := s.ShapeLine("ab", []port.FontRun{{Len: 2, Font: port.FontSpec{Family: fam, Size: 13}}})
		if got := s.FaceAt(l, 1); got != (port.Face{Family: fam, Source: port.FaceBuiltin}) {
			t.Errorf("%s: FaceAt = %+v", fam, got)
		}
	}
}

// Which face drew a run, with a host face as the code face: ASCII is the
// host's; CJK and emoji, which it lacks, are the fallback files' (macOS,
// where the files are known), never the host's and never a Go face's
// missing-glyph box. The host face loads no fallback file by itself: a line
// of ASCII leaves the files unloaded (the memory budget,
// zz_memory_test.go).
func TestFaceAtWithHostFace(t *testing.T) {
	for _, sys := range []bool{false, true} {
		s := newRenderer(sys)
		s.setScale(2)
		if err := s.LoadFont(hostMono); err != nil {
			t.Fatal(err)
		}
		if err := s.LoadFont(hostMono); err != nil { // the same bytes again: nothing to do
			t.Fatal(err)
		}
		code := port.FontSpec{Family: "Host Mono", Size: 13}
		ascii := "func main() {}"
		l := s.ShapeLine(ascii, []port.FontRun{{Len: len(ascii), Font: code}})
		for i := range ascii {
			if got := s.FaceAt(l, i); got != (port.Face{Family: "Host Mono", Source: port.FaceHost}) {
				t.Fatalf("system fonts %v: byte %d (%q) drawn by %+v", sys, i, ascii[i], got)
			}
		}
		for _, h := range s.fbHave {
			if h {
				t.Fatalf("system fonts %v: an ASCII line in a host face loaded a fallback file", sys)
			}
		}
		if !sys {
			continue
		}
		if runtime.GOOS != "darwin" {
			t.Log("fallback faces are asserted on macOS only")
			continue
		}
		if _, err := os.Stat(fallbackPaths[0]); err != nil {
			t.Skip("system fonts not at their usual place: ", err)
		}
		line := "x 世界 😀 y"
		l = s.ShapeLine(line, []port.FontRun{{Len: len(line), Font: code}})
		want := map[int]port.Face{
			0:                        {Family: "Host Mono", Source: port.FaceHost},
			strings.Index(line, "世"): {Family: "Hiragino Sans GB", Source: port.FaceFallback},
			strings.Index(line, "😀"): {Family: emojiFamily, Source: port.FaceFallback},
			strings.Index(line, "y"): {Family: "Host Mono", Source: port.FaceHost},
			strings.Index(line, "界"): {Family: "Hiragino Sans GB", Source: port.FaceFallback},
		}
		// (a space after CJK is drawn by the CJK face: Gio gives a space the
		// face of the text before it; spaceAdvance keeps its width the
		// family's, see shapeRun)
		for off, w := range want {
			if got := s.FaceAt(l, off); got != w {
				t.Errorf("byte %d (%q): drawn by %+v, want %+v", off, line[off:], got, w)
			}
		}
	}
}

// Gio matches family names folded (font.NormalizeFamily); hostFamily must
// give names folding leaves unchanged, so that two exact host families are
// two families to Gio, and unhostFamily must give the exact name back.
func TestHostFamilySurvivesGioFolding(t *testing.T) {
	names := []string{"Case", "case", "CASE", "Code Font", "CodeFont", "code\tfont", "Énorme", "énorme",
		"İstanbul", "istanbul", "100%", "%43ase", "a%2", "\xff\xfe", "host code", "Host Code", "ΣΑΣ", "σας"}
	seen := map[string]string{}
	for _, n := range names {
		h := hostFamily(n)
		if got := fontapi.NormalizeFamily(h); got != fontapi.NormalizeFamily(hostPrefix)+h[len(hostPrefix):] {
			t.Errorf("hostFamily(%q) = %q folds to %q", n, h, got)
		}
		k := fontapi.NormalizeFamily(h)
		if o, ok := seen[k]; ok {
			t.Errorf("%q and %q fold to the same Gio family %q", o, n, k)
		}
		seen[k] = n
		if back := unhostFamily(h); back != n {
			t.Errorf("unhostFamily(hostFamily(%q)) = %q", n, back)
		}
	}
}
