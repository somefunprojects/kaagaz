package fyneembed

import (
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

func TestPortColor(t *testing.T) {
	if c := portColor(color.NRGBA{0x12, 0x34, 0x56, 0x78}); c != 0x12345678 {
		t.Fatalf("%08x", uint32(c))
	}
	if c := portColor(color.RGBA{0x10, 0x20, 0x30, 0x80}); c&0xff != 0x80 || c>>24 < 0x1f || c>>24 > 0x20 { // premultiplied in, straight out
		t.Fatalf("%08x", uint32(c))
	}
	if portColor(nil) != 0 {
		t.Fatal("nil is unset")
	}
}

// Each mapped role is the Fyne colour of the same meaning; the rest keep
// the defaults; everything is opaque.
func TestThemeFromFyneMapsRoles(t *testing.T) {
	test.NewTempApp(t)
	for _, v := range []fyne.ThemeVariant{theme.VariantDark, theme.VariantLight} {
		th := theme.DefaultTheme()
		l := ThemeFromFyne(th, v)
		bg := portColor(th.Color(theme.ColorNameBackground, v)) | 0xff
		want := func(name string, got port.Color, n fyne.ThemeColorName) {
			t.Helper()
			if w := view.Over(portColor(th.Color(n, v)), bg); got != w {
				t.Errorf("variant %d %s: %08x, want %08x (%s)", v, name, uint32(got), uint32(w), n)
			}
		}
		if l.Canvas != bg {
			t.Errorf("canvas %08x want %08x", uint32(l.Canvas), uint32(bg))
		}
		want("Text", l.Text, theme.ColorNameForeground)
		want("Panel", l.Panel, theme.ColorNameInputBackground)
		want("Floating", l.Floating, theme.ColorNameMenuBackground)
		want("Hairline", l.Hairline, theme.ColorNameSeparator)
		want("ControlBorder", l.ControlBorder, theme.ColorNameInputBorder)
		want("Tertiary", l.Tertiary, theme.ColorNamePlaceHolder)
		want("You", l.You, theme.ColorNamePrimary)
		want("Added", l.Added, theme.ColorNameSuccess)
		want("Removed", l.Removed, theme.ColorNameError)
		want("NeedsYou", l.NeedsYou, theme.ColorNameWarning)
		want("Selection", l.Tints.Selection, theme.ColorNameSelection)
		if l.Light != (v == theme.VariantLight) {
			t.Errorf("variant %d: Light %v", v, l.Light)
		}
		if l.Agent != 0 || l.LineNumber != 0 || l.Secondary != 0 || l.Syntax != (view.Syntax{}) {
			t.Errorf("variant %d: unmapped roles set: %+v", v, l)
		}
		for _, c := range []port.Color{l.Canvas, l.Panel, l.Floating, l.Hairline, l.Text, l.Tertiary, l.You, l.Tints.Hover} {
			if c&0xff != 0xff {
				t.Errorf("variant %d: %08x not opaque", v, uint32(c))
			}
		}
		if l.Interface.Size != th.Size(theme.SizeNameText) {
			t.Errorf("interface size %v", l.Interface.Size)
		}
		r := l.Resolve()
		if r.Agent != view.DefaultTheme(v == theme.VariantDark).Agent {
			t.Errorf("variant %d: Agent not the default", v)
		}
		// Check runs; whatever it finds is reported, never fixed here.
		_ = l.Check()
	}
}

// A theme whose text is unreadable: the issue is there to report, and the
// colour is left as the theme has it.
type badTheme struct{ fyne.Theme }

func (b badTheme) Color(n fyne.ThemeColorName, v fyne.ThemeVariant) color.Color {
	switch n {
	case theme.ColorNameBackground:
		return color.NRGBA{0x20, 0x20, 0x20, 0xff}
	case theme.ColorNameForeground:
		return color.NRGBA{0x30, 0x30, 0x30, 0xff}
	}
	return b.Theme.Color(n, v)
}

func TestThemeFromFyneKeepsBadContrast(t *testing.T) {
	test.NewTempApp(t)
	l := ThemeFromFyne(badTheme{theme.DefaultTheme()}, theme.VariantDark)
	if l.Text != 0x303030ff {
		t.Fatalf("text adjusted to %08x", uint32(l.Text))
	}
	found := false
	for _, c := range l.Check() {
		found = found || c.Pair == "text on canvas"
	}
	if !found {
		t.Fatal("no text-on-canvas issue")
	}
}

// The pane gives the editor Fyne's look again when the theme changes, and
// not after Close.
func TestPaneFollowsThemeChange(t *testing.T) {
	a := test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	p := newPane(win, &fakeNative{win: win}, Options{}, nil, nil, nil)
	p.ed = &fakeEditor{}
	var got []view.Theme
	p.look = currentLook()
	p.followTheme(func(l view.Theme) []view.ContrastIssue { got = append(got, l); return l.Check() })

	a.Settings().SetTheme(badTheme{theme.DefaultTheme()})
	waitMain(t, func() bool { return len(got) == 1 })
	if got[0].Text != 0x303030ff {
		t.Fatalf("look after the change: text %08x", uint32(got[0].Text))
	}
	a.Settings().SetTheme(badTheme{theme.DefaultTheme()}) // same look: not sent again
	a.Settings().SetTheme(theme.DefaultTheme())
	waitMain(t, func() bool { return len(got) == 2 })
	p.Close()
	a.Settings().SetTheme(badTheme{theme.DefaultTheme()})
	fyne.DoAndWait(func() {})
	if len(got) != 2 {
		t.Fatalf("looks after Close: %d", len(got))
	}
}

func waitMain(t *testing.T, cond func() bool) {
	t.Helper()
	for range 200 {
		ok := false
		fyne.DoAndWait(func() { ok = cond() })
		if ok {
			return
		}
	}
	t.Fatal("condition never held")
}

// Creating and closing many panes on one app must unregister each pane from
// themeHub so Fyne's global Settings listener never pins closed panes.
func TestPaneThemeListenerUnregistersOnClose(t *testing.T) {
	a := test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	s := a.Settings()

	for range 20 {
		p := newPane(win, &fakeNative{win: win}, Options{}, nil, nil, nil)
		p.ed = &fakeEditor{}
		p.look = currentLook()
		p.followTheme(func(l view.Theme) []view.ContrastIssue { return nil })
		if err := p.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	}

	themeHub.mu.Lock()
	remaining := len(themeHub.panes[s])
	themeHub.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("themeHub still holds %d closed panes, want 0", remaining)
	}

	// A new live pane on the same Settings still receives updates via the shared listener.
	live := newPane(win, &fakeNative{win: win}, Options{}, nil, nil, nil)
	live.ed = &fakeEditor{}
	live.look = currentLook()
	var got []view.Theme
	live.followTheme(func(l view.Theme) []view.ContrastIssue { got = append(got, l); return nil })
	defer live.Close()

	s.SetTheme(badTheme{theme.DefaultTheme()})
	waitMain(t, func() bool { return len(got) == 1 })
}

// windowAlive must return false once a Fyne window is closed so RunNative is
// never called on a torn-down window during quit.
func TestWindowAliveFalseAfterClose(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewWindow(nil)
	if !windowAlive(win) {
		t.Fatal("windowAlive(open win) = false, want true")
	}
	if windowAlive(nil) {
		t.Fatal("windowAlive(nil) = true, want false")
	}
	win.Close()
	if windowAlive(win) {
		t.Fatal("windowAlive(closed win) = true, want false")
	}
}

type wrappedFyneWindow struct {
	fyne.Window
}

type nilCanvasWindow struct {
	fyne.Window
}

func (nilCanvasWindow) Canvas() fyne.Canvas { return nil }

// windowAlive and findLiveWindow must recognize host wrappers around a Fyne
// window by shared non-nil Canvas, and return false/nil once closed.
func TestWindowAliveWrappedWindow(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewWindow(nil)
	wrapped := &wrappedFyneWindow{Window: win}

	if !windowAlive(wrapped) {
		t.Fatal("windowAlive(wrapped open win) = false, want true")
	}
	if got := findLiveWindow(wrapped); got != win {
		t.Fatalf("findLiveWindow(wrapped) = %v, want underlying %v", got, win)
	}
	if windowAlive(nilCanvasWindow{Window: win}) {
		t.Fatal("windowAlive(nil canvas wrapper) = true, want false")
	}
	win.Close()
	if windowAlive(wrapped) {
		t.Fatal("windowAlive(wrapped closed win) = true, want false")
	}
	if got := findLiveWindow(wrapped); got != nil {
		t.Fatalf("findLiveWindow(wrapped closed) = %v, want nil", got)
	}
}
