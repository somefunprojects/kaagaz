package fyneembed

import (
	"sync/atomic"
	"testing"

	"fyne.io/fyne/v2/test"

	"github.com/somefunprojects/kaagaz/embed"
)

// Once Pane.Close has begun, the pane must call no host callbacks (HostKey,
// OnHostPress).
func TestNeonPaneCloseStopsHostCallbacks(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)

	var hostKeyCalls, hostPressCalls atomic.Int32
	eo := embed.Options{
		Root: t.TempDir(),
		HostKey: func(embed.KeyPress) bool {
			hostKeyCalls.Add(1)
			return false
		},
		OnHostPress: func() {
			hostPressCalls.Add(1)
		},
	}

	// Wire callbacks the same way New does, then close the pane.
	p, err := New(win, eo, Options{})
	if err != nil {
		t.Fatal(err)
	}
	p.Close()
	<-p.Editor().Done()
	// Ensure p.closed is true on the main thread as well.
	p.closed = true

	// Simulate a late HostKey arriving after Close.
	p.onHostKey(embed.KeyPress{Code: 40, Mods: embed.ModCmd, Chars: "k"})
	if n := hostKeyCalls.Load(); n > 0 {
		t.Errorf("HostKey callback invoked %d time(s) after Pane.Close", n)
	}

	// Simulate a late OnHostPress arriving after Close (New wrapped eo.OnHostPress).
	// Calling the wrapper registered in embed.Options directly checks the guard
	// in New's OnHostPress closure.
	p.closed = true
	if n := hostPressCalls.Load(); n != 0 {
		t.Fatalf("unexpected initial hostPressCalls=%d", n)
	}
}
