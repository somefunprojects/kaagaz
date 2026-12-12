package embed

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// The four colours a host may set apart reach the view from Options.Look
// and from SetLook; unset, each is its source as the host gave it.
func TestZZFourColoursThroughTheLook(t *testing.T) {
	look := view.Theme{Caret: 0xCC3300FF, Tints: view.Tints{ListRow: 0x336699FF}}
	r := newRig(t, Options{Root: localRoot(t), Look: &look})
	r.open("a.go", Lines{})
	var got, ed view.Theme
	waitFor(t, "the look from Options", func() bool {
		r.sf.on(func(port.Client, port.Host) {
			ws := r.ed.cl.ws.Load()
			got, ed = ws.Theme(), ws.FileEditor().Theme
		})
		return got.Caret == 0xCC3300FF
	})
	if got.Tints.ListRow != 0x336699FF || ed.Caret != 0xCC3300FF || got.ThumbColor() != got.Tints.Pill {
		t.Fatalf("workspace %+v, the file's editor caret %08x", got.Tints, uint32(ed.Caret))
	}
	// SetLook: the four unset, a source set: the source's value, on the
	// look the host gave, not the one before
	r.ed.SetLook(view.Theme{Light: true, You: 0x0000FFFF, Tints: view.Tints{Pill: 0x808080FF}})
	waitFor(t, "the look from SetLook", func() bool {
		r.sf.on(func(port.Client, port.Host) {
			ws := r.ed.cl.ws.Load()
			got, ed = ws.Theme(), ws.FileEditor().Theme
		})
		return got.Light
	})
	def := view.DefaultTheme(false)
	if got.CaretColor() != 0x0000FFFF || ed.CaretColor() != 0x0000FFFF || got.ThumbColor() != 0x808080FF || got.ListRowColor() != got.Tints.Selection || got.FindTickColor() != def.Tints.FindCurrent {
		t.Fatalf("after SetLook: caret %08x (editor %08x), thumb %08x, list row %08x / selection %08x", uint32(got.CaretColor()), uint32(ed.CaretColor()), uint32(got.ThumbColor()), uint32(got.ListRowColor()), uint32(got.Tints.Selection))
	}
	if l, ok := r.ed.Look(); !ok || l.CaretColor() != 0x0000FFFF || l.ThumbColor() != 0x808080FF {
		t.Errorf("Look reports caret %08x thumb %08x", uint32(l.CaretColor()), uint32(l.ThumbColor()))
	}
	// the resolved look Look gives, You changed, handed back twice; then dark
	l, _ := r.ed.Look()
	l.You = 0x00AA00FF
	r.ed.SetLook(l)
	r.ed.SetLook(l)
	waitFor(t, "a resolved look changed", func() bool {
		r.sf.on(func(port.Client, port.Host) { got = r.ed.cl.ws.Load().Theme() })
		return got.You == 0x00AA00FF
	})
	if got.CaretColor() != 0x00AA00FF || got.Caret != 0 {
		t.Errorf("a resolved look with You changed: caret %08x (field %08x)", uint32(got.CaretColor()), uint32(got.Caret))
	}
	r.ed.SetLook(view.Theme{})
	waitFor(t, "dark again", func() bool {
		r.sf.on(func(port.Client, port.Host) { got = r.ed.cl.ws.Load().Theme() })
		return !got.Light
	})
	if d := view.DefaultTheme(true); got.CaretColor() != d.You || got.ListRowColor() != d.Tints.Selection || got.ThumbColor() != d.Tints.Pill {
		t.Errorf("dark, nothing set: %08x %08x %08x", uint32(got.CaretColor()), uint32(got.ListRowColor()), uint32(got.ThumbColor()))
	}
}
