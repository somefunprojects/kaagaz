package giosurface

import (
	"os"
	"path/filepath"
	"testing"

	"gioui.org/font"
	"gioui.org/op"
	"gioui.org/text"
	"golang.org/x/image/math/fixed"

	"github.com/somefunprojects/kaagaz/port"
)

// loadedFiles names the fallback files a renderer's shaper holds.
func loadedFiles(s *renderer) []string {
	fallback.Lock()
	defer fallback.Unlock()
	var out []string
	for i, f := range fallback.files {
		if i < len(s.fbHave) && s.fbHave[i] {
			out = append(out, filepath.Base(f.path))
		}
	}
	return out
}

// Fallback files are parsed only when a line needs them, and only those.
func TestFallbackFilesLoadLazily(t *testing.T) {
	if _, err := os.Stat(fallbackPaths[0]); err != nil {
		t.Skip("system fonts not at their usual place: ", err)
	}
	s := newRenderer(true)
	s.setScale(2)
	shape := func(str string) { s.ShapeLine(str, []port.FontRun{{Len: len(str), Font: testFont}}) }
	shape("func f() { return nil } // plain code, «Go» fonts, Ελληνικά, Русский · ±")
	if got := loadedFiles(s); len(got) != 0 {
		t.Errorf("text the Go fonts cover loaded fallback files %v", got)
	}
	shape("中文")
	if got := loadedFiles(s); len(got) != 1 || got[0] != "Hiragino Sans GB.ttc" {
		t.Errorf("CJK loaded %v, want only Hiragino Sans GB", got)
	}
	shape("😀")
	if got := loadedFiles(s); len(got) != 2 || got[0] != "Apple Color Emoji.ttc" {
		t.Errorf("an emoji then loaded %v, want the emoji file added", got)
	}
	fallback.Lock()
	var em *fbFile
	for _, f := range fallback.files {
		if f.emoji {
			em = f
		}
	}
	fallback.Unlock()
	if em == nil || len(em.faces) != 1 {
		t.Errorf("emoji collection: want one parsed face, got %+v", em)
	}
}

// Every fallback file still draws after its file descriptor is closed: the
// faces hold copies, not a view of the file (the doubt in the memory note).
// One glyph from each face's character map is shaped, outlined and, for
// bitmap faces, rasterised from its table.
func TestFallbackFilesDrawAfterClose(t *testing.T) {
	if testing.Short() {
		t.Skip("parses every fallback file")
	}
	if _, err := os.Stat(fallbackPaths[0]); err != nil {
		t.Skip("system fonts not at their usual place: ", err)
	}
	n := 0
	for _, pat := range fallbackPaths {
		paths, _ := filepath.Glob(pat)
		for _, path := range paths {
			faces := mapFaces(path)
			if len(faces) == 0 {
				t.Errorf("%s: no face parsed", path)
				continue
			}
			for _, ff := range faces {
				it := ff.Face.Face().Cmap.Iter()
				var r rune
				for it.Next() {
					if c, _ := it.Char(); c > 0x20 {
						r = c
						break
					}
				}
				sh := text.NewShaper(text.NoSystemFonts(), text.WithCollection([]font.FontFace{ff}))
				sh.LayoutString(text.Parameters{Font: ff.Font, PxPerEm: fixed.I(28), MaxWidth: 1 << 20}, string(r))
				var gs []text.Glyph
				for g, ok := sh.NextGlyph(); ok; g, ok = sh.NextGlyph() {
					gs = append(gs, g)
				}
				var ops op.Ops
				sh.Shape(gs)
				if call := sh.Bitmaps(gs); call != (op.CallOp{}) {
					call.Add(&ops)
				}
				n++
			}
		}
	}
	t.Logf("%d faces drew a glyph after their file was closed", n)
}
