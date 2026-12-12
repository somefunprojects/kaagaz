package fyneembed

// Review of R100 (2026-11-26, fa68ece8), refinement (b): a panic in the
// editor's code inside any exported Pane method never reaches the caller
// (Fyne's main loop, the host's): it is recovered, reported once
// (Editor().Err wraps embed.ErrStopped), and the call returns. Show, Hide,
// FocusGained and FocusLost run the pane's own code (sync, the focus
// table, the native window's calls) unguarded today; the callbacks the
// pane schedules for itself are guarded, these entry points are not.

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/somefunprojects/kaagaz/embed"
)

// zzR100Native is the native window (the pane's own code: cgo on macOS,
// X11 on Linux) with a bug: once armed, every call panics.
type zzR100Native struct{ armed atomic.Bool }

func (n *zzR100Native) bug() {
	if n.armed.Load() {
		panic("native window bug")
	}
}
func (n *zzR100Native) handle() uintptr       { n.bug(); return 0 }
func (n *zzR100Native) contentWidth() float32 { n.bug(); return 0 }
func (n *zzR100Native) isKey() bool           { n.bug(); return true }
func (n *zzR100Native) x11() bool             { n.bug(); return false }

func TestZZRevR100PaneMethodPanicStaysInEditor(t *testing.T) {
	for _, m := range []struct {
		name string
		fn   func(p *Pane)
	}{
		{"Show", func(p *Pane) { p.Show() }},
		{"Hide", func(p *Pane) { p.Hide() }},
		{"FocusGained", func(p *Pane) { p.FocusGained() }},
		{"FocusLost", func(p *Pane) { p.FocusLost() }},
	} {
		t.Run(m.name, func(t *testing.T) {
			test.NewTempApp(t)
			win := test.NewTempWindow(t, nil)
			p, err := New(win, embed.Options{Root: hcRoot(t)}, Options{Sync: time.Hour})
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				p.CloseDiscard()
				p.Editor().CloseDiscard()
				<-p.Editor().Done()
			}()
			win.SetContent(container.NewHSplit(widget.NewEntry(), p))
			win.Resize(fyne.NewSize(600, 400))
			nat := &zzR100Native{}
			p.nat = nat
			nat.armed.Store(true)
			var r any
			func() {
				defer func() { r = recover() }()
				m.fn(p)
			}()
			if r != nil {
				t.Errorf("%s: the pane's panic reached the caller (Fyne's main loop): %v", m.name, r)
			}
			if err := p.Editor().Err(); !errors.Is(err, embed.ErrStopped) {
				t.Errorf("%s: the editor was not told of the pane's panic: Err = %v", m.name, err)
			}
		})
	}
}

// The pane's own code panics where it is guarded (its sync, run by
// fyne.Do): the pane stops its work and the editor stops. The host then
// closes the pane, as it would any: the editor must close too (Done), or
// the host waiting on Done before it exits hangs and the editor's
// goroutines and view stay. Today Close and CloseDiscard see the pane
// stopped and return at once, nil, leaving the editor open.
func TestZZRevR100PaneCloseAfterGuardedPanicClosesEditor(t *testing.T) {
	for _, end := range []string{"Close", "CloseDiscard"} {
		t.Run(end, func(t *testing.T) {
			test.NewTempApp(t)
			win := test.NewTempWindow(t, nil)
			p, err := New(win, embed.Options{Root: hcRoot(t)}, Options{Sync: time.Hour})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { p.Editor().CloseDiscard(); <-p.Editor().Done() }()
			win.SetContent(container.NewHSplit(widget.NewEntry(), p))
			win.Resize(fyne.NewSize(600, 400))
			nat := &zzR100Native{}
			p.nat = nat
			nat.armed.Store(true)
			p.guard("the pane's sync", p.sync) // what fyne.Do runs for the pane's sync
			nat.armed.Store(false)
			if err := p.Editor().Err(); !errors.Is(err, embed.ErrStopped) {
				t.Fatalf("the pane's guarded panic did not stop the editor: %v", err)
			}
			switch end {
			case "Close":
				if err := p.Close(); err != nil {
					t.Logf("Close: %v", err)
				}
			default:
				p.CloseDiscard()
			}
			select {
			case <-p.Editor().Done():
			case <-time.After(5 * time.Second):
				t.Fatalf("%s after the pane's panic: the editor never closed (Done open)", end)
			}
		})
	}
}
