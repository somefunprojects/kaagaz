package embed

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
)

// The look given in Options waits for the workspace, reaches it, and its
// contrast issues are reported, not fixed.
func TestLookFromOptionsReachesWorkspace(t *testing.T) {
	bad := view.Theme{Canvas: 0x202020FF, Text: 0x303030FF} // text barely visible
	r := newRig(t, Options{Root: localRoot(t), Look: &bad})
	r.saw(EvLook)
	ev := r.h.seen(EvLook)[0]
	if len(ev.Contrast) == 0 {
		t.Fatal("no contrast issue for text #303030 on #202020")
	}
	found := false
	for _, c := range ev.Contrast {
		found = found || c.Pair == "text on canvas"
	}
	if !found {
		t.Fatalf("issues %v lack text on canvas", ev.Contrast)
	}
	r.open("a.go", Lines{})
	var got view.Theme
	waitFor(t, "the look applied", func() bool {
		r.sf.on(func(port.Client, port.Host) { got = r.ed.cl.ws.Load().Theme() })
		return got.Text == 0x303030FF
	})
	if got.Text != 0x303030FF || got.Canvas != 0x202020FF {
		t.Fatalf("workspace look %+v", got)
	}
}

// SetLook after the workspace exists: applied at the next frame, issues
// returned at once; a default look has none.
func TestSetLookLater(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})
	if is := r.ed.SetLook(view.DefaultTheme(false)); len(is) != 0 {
		t.Fatalf("the light default has issues: %v", is)
	}
	var light bool
	waitFor(t, "the light look applied", func() bool {
		r.sf.on(func(port.Client, port.Host) { light = r.ed.cl.ws.Load().Theme().Light })
		return light
	})
	r.saw(EvLook)
}

func TestSetLookAfterClose(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	closeOK(t, r.ed)
	is := r.ed.SetLook(view.Theme{Canvas: 0x000000FF, Text: 0x010101FF})
	if len(is) == 0 {
		t.Fatal("issues are computed even when closed")
	}
}

func TestLayoutDefaultsToSideColumn(t *testing.T) {
	if (Options{}).Layout.ui() != ui.LayoutFile || LayoutSplit.ui() != ui.LayoutSplit {
		t.Fatal("layout mapping")
	}
}
