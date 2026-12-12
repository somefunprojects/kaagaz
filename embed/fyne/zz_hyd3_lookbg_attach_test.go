package fyneembed

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"github.com/somefunprojects/kaagaz/embed"
	"github.com/somefunprojects/kaagaz/view"
)

// SMALL: SetLook called after New and before the pane is attached/shown
// updates Editor.Look() at once, but Pane only repaints bg asynchronously via
// EvLook's fyne.Do (neither CreateRenderer nor Layout syncs bg from Look()).
// So the first frame drawn right after SetLook paints the old Options.Look
// canvas when EvLook's fyne.Do has not yet run on the main thread.
func TestZZHyd3LookbgSetLookBeforeAttachFirstFrame(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	dark := view.Theme{Canvas: 0x112233ff}
	light := view.Theme{Light: true, Canvas: 0xaabbccff}

	p := newLookPane(t, win, embed.Options{Root: hcRoot(t), Look: &dark})
	p.Editor().SetLook(light)
	win.SetContent(p)
	win.Resize(fyne.NewSize(300, 200))
	if got := framePixel(t, win, p); got != nrgba(light.Canvas) {
		t.Fatalf("first frame after SetLook before attach: got %v, want %v", got, nrgba(light.Canvas))
	}
}
