package fyneembed

import (
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"

	"github.com/somefunprojects/kaagaz/embed"
)

// BIG: When the host swaps editors by calling p.Editor().Sleep() (or Close)
// directly rather than p.Sleep(), p.stopPane() does not run until
// p.Editor().Done() closes. Even with startSync running, the old Pane
// keeps firing host callbacks (HostKey, OnFocus, OnFocusOut) after
// Editor().Sleep() decided to close.
func TestZZHydroHandoverPaneEditorSleepStopsCallbacksBeforeDone(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	dir := t.TempDir()
	root := t.TempDir()
	sc := []fyne.KeyboardShortcut{&desktop.CustomShortcut{KeyName: fyne.KeyK, Modifier: fyne.KeyModifierSuper}}

	var hostCalls atomic.Int32
	ed, err := embed.New(embed.Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ed.CloseDiscard()
		<-ed.Done()
	})

	p := newPane(win, &fakeNative{win: win, key: true, h: 0x1234}, Options{Shortcuts: sc, Sync: 5 * time.Millisecond},
		func(embed.KeyPress) bool { hostCalls.Add(1); return true },
		func(bool) { hostCalls.Add(1) },
		func(bool, embed.FocusCause) { hostCalls.Add(1) })
	p.ed, p.emb = ed, ed
	p.later = func(fn func()) { fn() }
	p.startSync()
	t.Cleanup(p.stopPane)

	if err := ed.Sleep(); err != nil {
		t.Fatalf("ed.Sleep: %v", err)
	}
	// Immediately after ed.Sleep() returns nil (before Done closes and before
	// startSync notices Done), Pane callbacks must not reach the host.
	if p.onHostKey(embed.KeyPress{Code: 40, Chars: "k", Mods: embed.ModCmd}) {
		t.Fatal("BIG: onHostKey took shortcut after ed.Sleep() decided to close")
	}
	p.viewFocus(true, embed.FocusPress)
	p.focusOut(false)
	if n := hostCalls.Load(); n != 0 {
		t.Fatalf("BIG: %d host callbacks fired on Pane after Editor().Sleep() decided to close", n)
	}
	_ = time.Millisecond
}
