package embed

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// A look with a face handed over as bytes: the files reach the view's
// shaper at its next frame and EvFonts says how that went (the test
// surface's shaper takes no files, so it refuses none; refusals are
// ui's TestHostFontsReachTheShaperAndRefusalsFallBack). The code size
// reaches the file's editor.
func TestSetLookWithFontReportsEvFonts(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})
	l := view.DefaultTheme(true)
	l.Code = port.FontSpec{Family: "Host Mono", Size: 19}
	l.CodeFont = "bytes of a font file"
	r.ed.SetLook(l)
	r.saw(EvFonts)
	if ev := r.h.seen(EvFonts)[0]; len(ev.Fonts) != 0 {
		t.Fatalf("issues %v from a shaper that takes no files", ev.Fonts)
	}
	var font port.FontSpec
	waitFor(t, "the code size applied", func() bool {
		r.sf.on(func(port.Client, port.Host) { font = r.ed.cl.ws.Load().FileEditor().Font })
		return font.Size == 19
	})
	if font.Family != "Host Mono" {
		t.Fatalf("the file's editor paints in %+v", font)
	}
}
