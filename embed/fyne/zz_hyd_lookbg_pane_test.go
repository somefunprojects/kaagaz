package fyneembed

import (
	"errors"
	"image/color"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/somefunprojects/kaagaz/embed"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// Promise: Refresh after Close preserves the last look's canvas and does not
// panic or revert to Fyne's input background.
func TestZZHydLookbgRefreshAfterClose(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	dark := view.Theme{Canvas: 0x112233ff}
	p, err := New(win, embed.Options{Root: hcRoot(t), Look: &dark}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	win.SetContent(p)
	win.Resize(fyne.NewSize(300, 200))
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	<-p.Editor().Done()
	p.Refresh()
	if got := bgOf(p); got != nrgba(dark.Canvas) {
		t.Fatalf("Refresh after Close: background %v, want %v", got, nrgba(dark.Canvas))
	}
}

// Promise (R100 & OnEvent wrapper): if the host's OnEvent panics on EvLook,
// the pane's background still updates to the new look, EvHostPanic is reported
// once, and later SetLooks still update both the pane and the host's OnEvent.
func TestZZHydLookbgHostOnEventPanicOnEvLook(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	first := view.Theme{Canvas: 0x112233ff}
	second := view.Theme{Light: true, Canvas: 0xaabbccff}
	third := view.Theme{Canvas: 0x445566ff}

	var hostPanics atomic.Int32
	var seenThird atomic.Bool
	var panickedOnce atomic.Bool
	p, err := New(win, embed.Options{
		Root: hcRoot(t),
		Look: &first,
		OnEvent: func(ev embed.Event) {
			if ev.Kind == embed.EvHostPanic {
				if errors.Is(ev.Err, embed.ErrHostPanic) {
					hostPanics.Add(1)
				}
				return
			}
			if ev.Kind == embed.EvLook {
				if !panickedOnce.Swap(true) {
					panic("host OnEvent panicked on EvLook")
				}
				if seenThird.Load() {
					return
				}
			}
		},
	}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		p.CloseDiscard()
		<-p.Editor().Done()
	}()

	p.Editor().SetLook(second)
	waitBg(t, p, nrgba(second.Canvas), "after SetLook with panicking OnEvent")
	seenThird.Store(true)
	p.Editor().SetLook(third)
	waitBg(t, p, nrgba(third.Canvas), "after later SetLook")

	end := time.Now().Add(2 * time.Second)
	for hostPanics.Load() == 0 && time.Now().Before(end) {
		time.Sleep(5 * time.Millisecond)
	}
	if hostPanics.Load() != 1 {
		t.Fatalf("EvHostPanic count = %d, want 1", hostPanics.Load())
	}
	if err := p.Editor().Err(); err != nil {
		t.Fatalf("Editor.Err() = %v, want nil", err)
	}
}

type customBgTheme struct {
	fyne.Theme
	bg color.Color
}

func (c customBgTheme) Color(n fyne.ThemeColorName, v fyne.ThemeVariant) color.Color {
	if n == theme.ColorNameBackground {
		return c.bg
	}
	return c.Theme.Color(n, v)
}

// Promise: themeChanged racing concurrent SetLook converges to Editor.Look().Canvas.
func TestZZHydLookbgThemeChangedRacingSetLook(t *testing.T) {
	a := test.NewTempApp(t)
	a.Settings().SetTheme(theme.DefaultTheme())
	win := test.NewTempWindow(t, nil)
	p, err := New(win, embed.Options{Root: hcRoot(t)}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		p.CloseDiscard()
		<-p.Editor().Done()
	}()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			a.Settings().SetTheme(customBgTheme{theme.DefaultTheme(), color.NRGBA{uint8(0x20 + i), 0x30, 0x40, 0xff}})
			time.Sleep(time.Millisecond)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			p.Editor().SetLook(view.Theme{Canvas: port.Color(0x50000000) | port.Color(i)<<16 | 0xff})
			time.Sleep(time.Millisecond)
		}
	}()
	wg.Wait()

	want, _ := p.Editor().Look()
	waitBg(t, p, nrgba(want.Canvas), "pane background converges to Editor.Look().Canvas")
}
