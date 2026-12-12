package fyneembed

// Host-crash review (2026-11-26): the promise attacked is "nothing the
// editor does can take the host process down", from the Fyne side: a real
// embed.Editor in a pane (Fyne's test driver; the view is never attached,
// no window opens), closed, slept, two at once, the theme changed around
// them, and every widget method after the end.

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/somefunprojects/kaagaz/embed"
)

func hcRoot(t *testing.T) string {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n\nfunc A() {}\n"), 0o644)
	return dir
}

// hcWidget calls every fyne.Widget / Focusable method the host's Fyne
// would, as Fyne would after the pane is closed or its window gone.
func hcWidget(p *Pane) {
	p.Show()
	p.Hide()
	p.Resize(fyne.NewSize(-5, -5))
	p.Resize(fyne.NewSize(0, 0))
	p.Move(fyne.NewPos(-1e9, 1e9))
	p.Refresh()
	_ = p.MinSize()
	p.FocusGained()
	p.FocusLost()
	p.TypedRune('x')
	p.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	_ = p.Editor()
}

func TestZZHostCrashPaneAfterEnd(t *testing.T) {
	for _, end := range []string{"close", "sleep", "discard"} {
		t.Run(end, func(t *testing.T) {
			a := test.NewTempApp(t)
			win := test.NewWindow(nil) // closed by the test itself
			p, err := New(win, embed.Options{Root: hcRoot(t), StateDir: t.TempDir()}, Options{Sync: 2 * time.Millisecond})
			if err != nil {
				t.Fatal(err)
			}
			win.SetContent(container.NewHSplit(widget.NewEntry(), p))
			win.Resize(fyne.NewSize(600, 400))
			_ = p.Editor().Open("a.go", embed.Lines{From: 1, To: 1})
			time.Sleep(50 * time.Millisecond)
			switch end {
			case "close":
				if err := p.Close(); err != nil {
					t.Fatal(err)
				}
			case "sleep":
				if err := p.Sleep(); err != nil {
					t.Fatal(err)
				}
			case "discard":
				p.CloseDiscard()
			}
			a.Settings().SetTheme(badTheme{theme.DefaultTheme()})
			hcWidget(p)
			var wg sync.WaitGroup
			for range 4 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					_ = p.Close()
					_ = p.Sleep()
					p.CloseDiscard()
					_ = p.Editor().Open("a.go", embed.Lines{})
				}()
			}
			wg.Wait()
			win.Close()
			hcWidget(p)
			a.Settings().SetTheme(theme.DefaultTheme())
			<-p.Editor().Done()
			time.Sleep(20 * time.Millisecond) // a sync tick after the window closed
		})
	}
}

// Two panes in one app: one closes while the theme changes and the other
// keeps running, then the window holding both closes.
func TestZZHostCrashTwoPanesOneApp(t *testing.T) {
	a := test.NewTempApp(t)
	win := test.NewWindow(nil) // closed by the test itself
	root := hcRoot(t)
	p1, err := New(win, embed.Options{Root: root}, Options{Sync: 2 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := New(win, embed.Options{Root: root}, Options{Sync: 2 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	win.SetContent(container.NewHSplit(p1, p2))
	win.Resize(fyne.NewSize(800, 400))
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); p1.CloseDiscard() }()
	go func() {
		defer wg.Done()
		for i := range 10 {
			if i%2 == 0 {
				a.Settings().SetTheme(badTheme{theme.DefaultTheme()})
			} else {
				a.Settings().SetTheme(theme.DefaultTheme())
			}
		}
	}()
	wg.Wait()
	_ = p2.Editor().Open("a.go", embed.Lines{})
	hcWidget(p1)
	win.Close()
	hcWidget(p2)
	p2.CloseDiscard()
	<-p1.Editor().Done()
	<-p2.Editor().Done()
}

// New with a window the host does not have yet (nil) must refuse or make a
// pane that Fyne can lay out and focus without crashing.
func TestZZHostCrashPaneNilWindow(t *testing.T) {
	test.NewTempApp(t)
	p, err := New(nil, embed.Options{Root: hcRoot(t)}, Options{Sync: 2 * time.Millisecond})
	if err != nil {
		return // refused: fine
	}
	defer p.CloseDiscard()
	other := test.NewTempWindow(t, nil)
	other.SetContent(p) // the host puts it in a window later
	time.Sleep(20 * time.Millisecond)
	hcWidget(p)
	other.Canvas().Focus(p)
}
