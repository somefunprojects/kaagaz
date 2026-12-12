package embed

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Review of 4ab78d883 (capture flips at once). The host decides a key at
// HostKey time (KeyPress.Capturing) but the editor decides it later, when
// the view delivers it to Workspace.Event (in giosurface: at the next Gio
// frame, after the main thread returned from keyDown). A capture toggle
// between those two instants (the host's own toggle key or button, typed
// while the UI goroutine is busy or within one frame) is not covered by the
// fix: with capture on, the host declines Cmd-K (Capturing true); capture
// goes off; the editor then sees Cmd-K as a key the host keeps (reserved)
// and swallows it (frame.go: "a key the host keeps that reached the view
// all the same"). Neither side acts: the key is dropped by both.
func TestZZCap1CaptureOffBetweenHostKeyAndEvent(t *testing.T) {
	kh := &keyHost{sc: harnessShortcuts()}
	r := newRig(t, Options{Root: localRoot(t), Shortcuts: kh.sc, HostKey: kh.hostKey})
	r.open("a.go", Lines{From: 3, To: 3})
	r.ed.SetCapture(true)
	r.settle()

	var hostTook bool
	r.sf.on(func(c port.Client, h port.Host) {
		// main thread: keyDown asks the host; capture is on, so it declines
		k := KeyPress{Code: 40, Chars: "k", Mods: primary()}
		hostTook = r.sf.opts.HostKey != nil && r.sf.opts.HostKey(k)
		if hostTook {
			return
		}
		// main thread, right after keyDown returned: the host turns capture off
		done := make(chan struct{})
		go func() { r.ed.SetCapture(false); close(done) }()
		<-done
		// the view's goroutine, later: the key reaches the editor
		c.Event(h, port.Stroke{Key: port.KeyRune, Rune: 'K', Mods: port.ModCmd})
		c.Event(h, port.KeyRelease{Key: port.KeyRune, Rune: 'K'})
	})
	r.settle()

	if hostTook {
		t.Fatalf("control: host took Cmd-K with capture on")
	}
	if p := r.ed.State().Pane; p != "comment" {
		t.Fatalf("Cmd-K dropped by both: the host declined it (capture on at HostKey), the editor swallowed it as the host's (capture off at Event); pane %q, want \"comment\"", p)
	}
}
