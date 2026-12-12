package fyneembed

import (
	"image/color"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/somefunprojects/kaagaz/embed"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// The pane's background is the canvas colour of the look the editor
// paints with (DECISIONS.md, "The pane's background"): from New on, after
// a host's later SetLook (with no Refresh), after a followed theme change,
// for a Look whose canvas is unset, and across Sleep and the next pane.

func nrgba(c port.Color) color.NRGBA {
	return color.NRGBA{R: uint8(c >> 24), G: uint8(c >> 16), B: uint8(c >> 8), A: uint8(c)}
}

// bgOf reads the pane's background on the main thread.
func bgOf(p *Pane) (c color.Color) {
	fyne.DoAndWait(func() { c = p.bg.FillColor })
	return c
}

// waitBg waits (up to 2 s) for the background to be want.
func waitBg(t *testing.T, p *Pane, want color.Color, what string) {
	t.Helper()
	end := time.Now().Add(2 * time.Second)
	for time.Now().Before(end) {
		if bgOf(p) == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%s: background %v, want %v", what, bgOf(p), want)
}

// inputBg is Fyne's input background in the app's theme: the colour the
// pane must never show once a look is set.
func inputBg() color.Color {
	s := fyne.CurrentApp().Settings()
	return s.Theme().Color(theme.ColorNameInputBackground, s.ThemeVariant())
}

// framePixel is the colour Fyne draws at the pane's centre (the test
// driver has no native view: the background is what shows there).
func framePixel(t *testing.T, win fyne.Window, p *Pane) color.NRGBA {
	t.Helper()
	img := win.Canvas().Capture()
	pos := fyne.CurrentApp().Driver().AbsolutePositionForObject(p)
	sz := p.Size()
	scale := win.Canvas().Scale()
	x, y := int((pos.X+sz.Width/2)*scale), int((pos.Y+sz.Height/2)*scale)
	return color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
}

func newLookPane(t *testing.T, win fyne.Window, eo embed.Options) *Pane {
	t.Helper()
	p, err := New(win, eo, Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // the editor's work over before the test's folders go
		p.CloseDiscard()
		select {
		case <-p.Editor().Done():
		case <-time.After(10 * time.Second):
			t.Error("the editor's Close did not finish")
		}
	})
	return p
}

func TestPaneBackgroundIsLookCanvasFromFirstFrame(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	look := view.Theme{Canvas: 0x112233ff}
	p := newLookPane(t, win, embed.Options{Root: hcRoot(t), Look: &look})
	want := nrgba(look.Canvas)
	if got := bgOf(p); got != want {
		t.Fatalf("after New, before it is shown: background %v, want the Look's canvas %v", got, want)
	}
	win.SetContent(p)
	win.Resize(fyne.NewSize(300, 200))
	if got := framePixel(t, win, p); got != want {
		t.Fatalf("first frame: pixel %v, want the Look's canvas %v (Fyne's input background is %v)", got, want, inputBg())
	}
	p.Refresh()
	if got := bgOf(p); got != want {
		t.Fatalf("after Refresh: background %v, want %v", got, want)
	}
}

// A host's later SetLook (a light/dark switch): the background follows by
// itself (EvLook), and stays after a Refresh.
func TestPaneBackgroundFollowsHostSetLook(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	dark := view.Theme{Canvas: 0x112233ff}
	var mu sync.Mutex
	var looks int
	p := newLookPane(t, win, embed.Options{Root: hcRoot(t), Look: &dark, OnEvent: func(ev embed.Event) {
		if ev.Kind == embed.EvLook {
			mu.Lock()
			looks++
			mu.Unlock()
		}
	}})
	win.SetContent(p)

	light := view.Theme{Light: true, Canvas: 0xaabbccff}
	p.Editor().SetLook(light)
	waitBg(t, p, nrgba(light.Canvas), "after SetLook(light), no Refresh")
	p.Refresh()
	if got := bgOf(p); got != nrgba(light.Canvas) {
		t.Fatalf("after SetLook and Refresh: background %v, want %v", got, nrgba(light.Canvas))
	}
	if got := framePixel(t, win, p); got != nrgba(light.Canvas) {
		t.Fatalf("frame after SetLook: pixel %v, want %v", got, nrgba(light.Canvas))
	}

	p.Editor().SetLook(dark) // and back
	waitBg(t, p, nrgba(dark.Canvas), "after SetLook(dark) again")

	// The host's own OnEvent still hears every EvLook (New's, two SetLooks).
	end := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		n := looks
		mu.Unlock()
		if n == 3 {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the host's OnEvent heard %d EvLook, want 3", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A Look with no canvas (0, unset) is painted by the view in the default
// canvas of its variant: the pane shows that, not Fyne's input background.
// A translucent canvas is painted as given, as the view paints it.
func TestPaneBackgroundUnsetAndTranslucentCanvas(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	for _, tc := range []struct {
		name string
		look view.Theme
		want port.Color
	}{
		{"zero look", view.Theme{}, view.DefaultTheme(true).Canvas},
		{"light, no canvas", view.Theme{Light: true}, view.DefaultTheme(false).Canvas},
		{"transparent canvas", view.Theme{Canvas: 0x11223300}, 0x11223300},
		{"translucent canvas", view.Theme{Canvas: 0x11223380}, 0x11223380},
	} {
		l := tc.look
		p := newLookPane(t, win, embed.Options{Root: hcRoot(t), Look: &l})
		if got := bgOf(p); got != nrgba(tc.want) {
			t.Errorf("%s: background %v, want %v", tc.name, got, nrgba(tc.want))
		}
		if got := bgOf(p); got == inputBg() {
			t.Errorf("%s: background is Fyne's input background", tc.name)
		}
	}
	// SetLook to a look with no canvas: the variant's default.
	dark := view.Theme{Canvas: 0x112233ff}
	p := newLookPane(t, win, embed.Options{Root: hcRoot(t), Look: &dark})
	p.Editor().SetLook(view.Theme{Light: true})
	waitBg(t, p, nrgba(view.DefaultTheme(false).Canvas), "SetLook(light, no canvas)")
}

// Following Fyne's theme (no Look given): the background is the editor's
// canvas (Fyne's Background), not Fyne's input background, and follows a
// theme change.
func TestPaneBackgroundFollowsFyneTheme(t *testing.T) {
	a := test.NewTempApp(t)
	a.Settings().SetTheme(theme.DefaultTheme())
	win := test.NewTempWindow(t, nil)
	p := newLookPane(t, win, embed.Options{Root: hcRoot(t)})
	want := nrgba(currentLook().Canvas)
	if got := bgOf(p); got != want {
		t.Fatalf("after New following the theme: background %v, want the theme's canvas %v (input background %v)", got, want, inputBg())
	}
	a.Settings().SetTheme(badTheme{theme.DefaultTheme()}) // background 0x202020
	waitBg(t, p, color.NRGBA{0x20, 0x20, 0x20, 0xff}, "after the theme change")
}

// Sleep, a SetLook during and after it, then the next pane on the same
// Options (Wake): the slept pane's background stays as it was and nothing
// panics; the new pane has the Options' Look from its first frame.
func TestPaneBackgroundAcrossSleepAndWake(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	first := view.Theme{Canvas: 0x112233ff}
	eo := embed.Options{Root: hcRoot(t), StateDir: filepath.Join(t.TempDir(), "state"), Look: &first}
	p, err := New(win, eo, Options{})
	if err != nil {
		t.Fatal(err)
	}
	second := view.Theme{Light: true, Canvas: 0xaabbccff}
	p.Editor().SetLook(second)
	waitBg(t, p, nrgba(second.Canvas), "after SetLook before Sleep")

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { // SetLook racing Sleep
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			c := port.Color(0x445566ff)
			if i%2 == 1 {
				c = second.Canvas
			}
			p.Editor().SetLook(view.Theme{Canvas: c})
			time.Sleep(100 * time.Microsecond)
		}
	}()
	time.Sleep(20 * time.Millisecond)
	if err := p.Sleep(); err != nil {
		close(stop)
		wg.Wait()
		t.Fatalf("Sleep: %v", err)
	}
	close(stop)
	wg.Wait()
	slept := bgOf(p)
	p.Editor().SetLook(view.Theme{Canvas: 0x778899ff}) // after Sleep: the editor is closed
	fyne.DoAndWait(func() {})
	time.Sleep(50 * time.Millisecond)
	if got := bgOf(p); got != slept {
		t.Fatalf("SetLook after Sleep changed the slept pane's background: %v, was %v", got, slept)
	}
	select {
	case <-p.Editor().Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the slept editor did not finish")
	}

	next := newLookPane(t, win, eo)
	if got := bgOf(next); got != nrgba(first.Canvas) {
		t.Fatalf("the woken pane: background %v, want the Options' Look %v", got, nrgba(first.Canvas))
	}
	next.Editor().SetLook(second)
	waitBg(t, next, nrgba(second.Canvas), "SetLook after Wake")
}
