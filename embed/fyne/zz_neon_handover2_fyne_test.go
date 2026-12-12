package fyneembed

import (
	"image/color"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/somefunprojects/kaagaz/embed"
)

type countingTheme struct {
	base  fyne.Theme
	calls atomic.Int32
}

func (t *countingTheme) Color(n fyne.ThemeColorName, v fyne.ThemeVariant) color.Color {
	t.calls.Add(1)
	return t.base.Color(n, v)
}
func (t *countingTheme) Font(s fyne.TextStyle) fyne.Resource     { return t.base.Font(s) }
func (t *countingTheme) Icon(n fyne.ThemeIconName) fyne.Resource { return t.base.Icon(n) }
func (t *countingTheme) Size(n fyne.ThemeSizeName) float32       { return t.base.Size(n) }

// SMALL: Pane.themeChanged checks <-p.stop instead of p.stopped(). When the
// host calls p.Editor().Sleep() (or Close) directly, p.emb.Closing() is true
// immediately at the decision while p.stop stays open until Done closes, so
// themeChanged still calls into the host's fyne.Theme after the decision.
func TestZZNeonHandover2PaneThemeChangedAfterEditorSleepDecision(t *testing.T) {
	app := test.NewTempApp(t)
	ct := &countingTheme{base: theme.DefaultTheme()}
	app.Settings().SetTheme(ct)
	win := test.NewTempWindow(t, nil)

	dir := t.TempDir()
	root := t.TempDir()
	ed, err := embed.New(embed.Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ed.CloseDiscard()
		<-ed.Done()
	})

	p := newPane(win, &fakeNative{win: win, key: true, h: 0x1234}, Options{Sync: time.Hour}, nil, nil, nil)
	p.ed, p.emb = ed, ed
	p.followTheme(ed.SetLook)
	t.Cleanup(p.stopPane)

	if err := ed.Sleep(); err != nil {
		t.Fatalf("ed.Sleep: %v", err)
	}
	if !ed.Closing() {
		t.Fatal("ed.Closing() = false after Sleep returned nil")
	}

	ct.calls.Store(0)
	p.themeChanged()
	if n := ct.calls.Load(); n != 0 {
		t.Fatalf("SMALL: Pane.themeChanged called host fyne.Theme %d times after Editor().Sleep() decided to close", n)
	}
}
