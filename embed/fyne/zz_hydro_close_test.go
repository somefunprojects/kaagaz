package fyneembed

import (
	"sync"
	"sync/atomic"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"

	"github.com/somefunprojects/kaagaz/embed"
)

type countingFakeEditor struct {
	fakeEditor
	focusCalls   atomic.Int32
	restoreCalls atomic.Int32
	blurCalls    atomic.Int32
	frameCalls   atomic.Int32
	hiddenCalls  atomic.Int32
}

func (f *countingFakeEditor) Focus()                      { f.focusCalls.Add(1) }
func (f *countingFakeEditor) Restore()                    { f.restoreCalls.Add(1) }
func (f *countingFakeEditor) Blur()                       { f.blurCalls.Add(1) }
func (f *countingFakeEditor) SetFrame(x, y, w, h float32) { f.frameCalls.Add(1) }
func (f *countingFakeEditor) SetHidden(h bool)            { f.hiddenCalls.Add(1) }

// Promise: once Pane.Close has begun (even from another goroutine before
// fyne.Do sets p.closed), FocusGained, FocusLost and sync do not touch the
// editor or call host callbacks.
func TestHydroPaneCloseFocusGainedRace(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	var foci atomic.Int32
	p := newPane(win, &fakeNative{win: win}, Options{}, nil, nil, func(bool, embed.FocusCause) {
		foci.Add(1)
	})
	fe := &countingFakeEditor{}
	p.ed = fe
	p.later = func(func()) {} // hold fyne.Do-style deferred work

	// Close from another goroutine: p.stop is closed, p.closed is not yet true
	// if fyne.Do has not run yet.
	p.Close()
	p.closed = false // simulate main thread running FocusGained/sync before fyne.Do(p.closed = true)

	p.FocusGained()
	p.FocusLost()
	p.sync()

	if fe.focusCalls.Load() != 0 || fe.restoreCalls.Load() != 0 || fe.blurCalls.Load() != 0 ||
		fe.frameCalls.Load() != 0 || fe.hiddenCalls.Load() != 0 {
		t.Fatalf("after Pane.Close, editor methods were called: focus=%d restore=%d blur=%d frame=%d hidden=%d",
			fe.focusCalls.Load(), fe.restoreCalls.Load(), fe.blurCalls.Load(), fe.frameCalls.Load(), fe.hiddenCalls.Load())
	}
	if foci.Load() != 0 {
		t.Fatalf("OnFocus called %d times after Close", foci.Load())
	}
}

// Promise: Pane.Close, Pane.CloseDiscard and Pane.Sleep called from several
// goroutines at once never panic and never invoke host callbacks after.
func TestHydroPaneCloseSleepCloseDiscardConcurrent(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	sc := []fyne.KeyboardShortcut{&desktop.CustomShortcut{KeyName: fyne.KeyK, Modifier: fyne.KeyModifierSuper}}

	for round := range 200 {
		var hostCalls atomic.Int32
		ed, err := embed.New(embed.Options{Root: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		p := newPane(win, &fakeNative{win: win}, Options{Shortcuts: sc},
			func(embed.KeyPress) bool { hostCalls.Add(1); return true },
			func(bool) { hostCalls.Add(1) },
			func(bool, embed.FocusCause) { hostCalls.Add(1) })
		p.ed, p.emb = ed, ed

		start := make(chan struct{})
		var wg sync.WaitGroup
		for g := range 6 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				switch g % 3 {
				case 0:
					p.Close()
				case 1:
					_ = p.Sleep()
				case 2:
					p.CloseDiscard()
				}
			}()
		}
		close(start)
		wg.Wait()
		<-ed.Done()

		if p.onHostKey(embed.KeyPress{Code: 40, Chars: "k", Mods: embed.ModCmd}) {
			t.Fatalf("round %d: onHostKey took shortcut after close", round)
		}
		p.viewFocus(false, embed.FocusLost)
		p.focusOut(false)
		p.hostPress()
		if hostCalls.Load() != 0 {
			t.Fatalf("round %d: host callbacks called %d times after close", round, hostCalls.Load())
		}
	}
}
