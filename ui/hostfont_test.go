package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// loaderShaper is the test shaper with a port.FontLoader that takes files
// starting "FONT" and refuses the rest.
type loaderShaper struct {
	testShaper
	loaded map[string]string
}

func (s *loaderShaper) LoadFont(f port.FontFile) error {
	if !strings.HasPrefix(f.Data, "FONT") {
		return errors.New("not a TrueType or OpenType font")
	}
	s.loaded[f.Family] = f.Data
	return nil
}

// Faces handed over as bytes (R47(4)) reach the frame's shaper once per
// theme; one it refuses is reported with its reason and its role is
// painted in the default face, nothing else of the theme lost. A new code
// size reaches every view, the multibuffer in the review's place too.
func TestHostFontsReachTheShaperAndRefusalsFallBack(t *testing.T) {
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n\nfunc A() {}\n", "b.go": "package b\n"}, "a.go", nil)
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-1"}); err != nil {
		t.Fatal(err)
	}
	sh := &loaderShaper{testShaper: testShaper{W: 8}, loaded: map[string]string{}}
	frame := func() {
		w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: 2}, s.c, sh)
	}
	frame()
	if _, gen := w.FontIssues(); gen != 0 {
		t.Fatalf("a theme with no font files loaded fonts (%d)", gen)
	}

	th := w.Theme()
	th.Code = port.FontSpec{Size: 20} // no family: the bytes are "host code"
	th.CodeFont = "FONT code bytes"
	th.Interface = port.FontSpec{Family: "Host Sans", Size: 15}
	th.InterfaceFont = "garbage"
	th.Canvas = 0x101010FF
	w.SetTheme(th)
	frame()
	issues, gen := w.FontIssues()
	if gen != 1 || len(issues) != 1 || issues[0].Role != view.RoleInterface || issues[0].Family != "Host Sans" ||
		!strings.Contains(issues[0].String(), "not a TrueType") {
		t.Fatalf("issues %v (load %d), want the interface face refused with its reason", issues, gen)
	}
	if sh.loaded[view.HostCodeFamily] != "FONT code bytes" {
		t.Errorf("the code face's bytes did not reach the shaper: %v", sh.loaded)
	}
	got := w.Theme()
	if got.Code.Family != view.HostCodeFamily || got.Code.Size != 20 {
		t.Errorf("code face %+v, want the host's at 20", got.Code)
	}
	if got.Interface.Family != "Go" || got.Interface.Size != 15 || got.InterfaceFont != "" {
		t.Errorf("interface face %+v: want the default family at the host's size, its bytes dropped", got.Interface)
	}
	if got.Canvas != 0x101010FF {
		t.Errorf("the fallback lost the rest of the theme")
	}
	if !strings.Contains(w.Message(), "Host Sans") {
		t.Errorf("the strip does not say the font was refused: %q", w.Message())
	}
	for _, ed := range []*view.Editor{w.FileEditor()} {
		if ed.Font.Size != 20 || ed.Font.Family != view.HostCodeFamily {
			t.Errorf("the file's editor paints in %+v", ed.Font)
		}
	}
	if w.listResults() == nil || w.listResults().list.Font.Size != 20 {
		t.Errorf("the multibuffer did not take the new code size")
	}

	// once per theme: a frame more loads nothing
	frame()
	if _, g := w.FontIssues(); g != 1 {
		t.Errorf("fonts loaded again without a new theme (%d)", g)
	}
	// a new shaper (another surface) is handed the files again
	sh2 := &loaderShaper{testShaper: testShaper{W: 8}, loaded: map[string]string{}}
	w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: 2}, s.c, sh2)
	if sh2.loaded[view.HostCodeFamily] == "" {
		t.Errorf("a new shaper was not given the code face")
	}
}
