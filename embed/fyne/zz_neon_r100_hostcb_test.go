package fyneembed

import (
	"errors"
	"image/color"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/somefunprojects/kaagaz/embed"
)

// R100 (review): OnTypedRune on the host's Fyne canvas is a host callback.
// Pane.TypedRune calls it without callHost, so a panic in it stops the
// editor (ErrStopped) instead of reporting EvHostPanic and keeping it running.
func TestZZNeonR100TypedRuneHostPanicKeepsEditorRunning(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	win.Canvas().SetOnTypedRune(func(rune) { panic("host OnTypedRune bug") })
	hostPanics := make(chan error, 4)
	stopped := make(chan error, 4)
	p, err := New(win, embed.Options{
		Root: hcRoot(t),
		OnEvent: func(ev embed.Event) {
			switch ev.Kind {
			case embed.EvHostPanic:
				hostPanics <- ev.Err
			case embed.EvStopped:
				stopped <- ev.Err
			}
		},
	}, Options{Sync: 2 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { p.CloseDiscard(); <-p.Editor().Done() }()

	p.TypedRune('x')

	select {
	case err := <-stopped:
		t.Fatalf("host OnTypedRune panic stopped the editor (EvStopped: %v), want EvHostPanic and editor kept running", err)
	case err := <-hostPanics:
		if !errors.Is(err, embed.ErrHostPanic) {
			t.Fatalf("EvHostPanic Err = %v, want ErrHostPanic", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no EvHostPanic reported after host OnTypedRune panicked")
	}
	if err := p.Editor().Err(); err != nil {
		t.Fatalf("Editor.Err() = %v after host OnTypedRune panic, want nil", err)
	}
}

type zzNeonPanicTheme struct{ fyne.Theme }

func (zzNeonPanicTheme) Color(fyne.ThemeColorName, fyne.ThemeVariant) color.Color {
	panic("host theme Color bug")
}

// R100 (review): ThemeFromFyne is an exported function that invokes the host's
// fyne.Theme. It has no safego.Catch, so a panic in the host's theme escapes
// out of ThemeFromFyne to the host caller.
func TestZZNeonR100ThemeFromFynePanicDoesNotEscape(t *testing.T) {
	test.NewTempApp(t)
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic in host theme escaped exported ThemeFromFyne: %v", r)
		}
	}()
	_ = ThemeFromFyne(zzNeonPanicTheme{theme.DefaultTheme()}, theme.VariantDark)
}

// R100 (review): when the host's Fyne theme panics on a theme change,
// themeChanged runs under pane.guard (Host: false), stopping the editor
// instead of reporting EvHostPanic and keeping the editor running.
func TestZZNeonR100ThemeChangeHostPanicKeepsEditorRunning(t *testing.T) {
	a := test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	hostPanics := make(chan error, 4)
	stopped := make(chan error, 4)
	p, err := New(win, embed.Options{
		Root: hcRoot(t),
		OnEvent: func(ev embed.Event) {
			switch ev.Kind {
			case embed.EvHostPanic:
				hostPanics <- ev.Err
			case embed.EvStopped:
				stopped <- ev.Err
			}
		},
	}, Options{Sync: 2 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { p.CloseDiscard(); <-p.Editor().Done() }()

	a.Settings().SetTheme(zzNeonPanicTheme{theme.DefaultTheme()})

	select {
	case err := <-stopped:
		t.Fatalf("host theme panic on theme change stopped the editor (EvStopped: %v), want EvHostPanic and editor kept running", err)
	case err := <-hostPanics:
		if !errors.Is(err, embed.ErrHostPanic) {
			t.Fatalf("EvHostPanic Err = %v, want ErrHostPanic", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no EvHostPanic reported after host theme panicked on theme change")
	}
	if err := p.Editor().Err(); err != nil {
		t.Fatalf("Editor.Err() = %v after host theme panic, want nil", err)
	}
}
