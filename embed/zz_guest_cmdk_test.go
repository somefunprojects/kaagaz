package embed

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Regression test for the macOS guest miniharness -selftest failures
// ("capture: Cmd-K comments", "UI thread: Cmd-K comments", and intermittently
// "check click: Cmd-K comments"), introduced by commit 96c621949.
//
// Editor.SetCapture stores e.capture immediately (so HostKey sees
// KeyPress.Capturing == true and declines Cmd-K for the host) while queuing
// ws.SetCapture via e.cl.do -> ws.Post, which only drains at the top of
// Workspace.Frame. In a Gio frame (backend/giosurface/gio.go build), input
// events drain via Client.Event before Client.Frame runs; a Cmd-K pressed
// after SetCapture(true) and before a Frame finishes is declined by HostKey
// (e.capture == true) and ignored by Workspace.Event (ws.keysCaptured ==
// false), dropping the key on both sides.
func TestZZGuestCmdKCaptureOnBeforeFrame(t *testing.T) {
	kh := &keyHost{sc: harnessShortcuts()}
	r := newRig(t, Options{Root: localRoot(t), Shortcuts: kh.sc, HostKey: kh.hostKey})
	r.open("a.go", Lines{From: 3, To: 3})
	r.settle()

	// Positive control: with capture off, Cmd-K goes to the host.
	r.pressCmdK()
	if kh.took() != 1 {
		t.Fatalf("capture off: Cmd-K did not reach host (took %d)", kh.took())
	}
	if p := r.ed.State().Pane; p == "comment" {
		t.Fatalf("capture off: Cmd-K opened comment box (pane %q)", p)
	}

	// Hold the UI goroutine so no Frame can run between SetCapture(true) and
	// the Cmd-K Event, matching giosurface's drain-before-paint order.
	var hostTook bool
	r.sf.on(func(c port.Client, h port.Host) {
		done := make(chan struct{})
		go func() {
			r.ed.SetCapture(true)
			close(done)
		}()
		<-done

		k := KeyPress{Code: 40, Chars: "k", Mods: primary()}
		hostTook = r.sf.opts.HostKey != nil && r.sf.opts.HostKey(k)
		if !hostTook {
			c.Event(h, port.Stroke{Key: port.KeyRune, Rune: 'K', Mods: port.ModCmd})
			c.Event(h, port.KeyRelease{Key: port.KeyRune, Rune: 'K'})
		}
	})
	r.settle()

	if hostTook || kh.took() != 1 {
		t.Fatalf("capture on: host took Cmd-K (hostTook=%v, took=%d)", hostTook, kh.took())
	}
	if p := r.ed.State().Pane; p != "comment" {
		t.Fatalf("capture on before frame: Cmd-K was dropped (host took %v, pane %q; want \"comment\")", hostTook, p)
	}
	r.sf.key(port.KeyEscape, 0)
	r.state("comment box closed", func(s State) bool { return s.Pane != "comment" })
}

// Symmetric case: turning capture off immediately switches HostKey back to
// non-capturing, so a host-keymap binding delivered to Client.Event before the
// next Frame must see the host keymap (not the stale standalone keymap).
func TestZZGuestCmdKCaptureOffBeforeFrame(t *testing.T) {
	kh := &keyHost{sc: harnessShortcuts()}
	r := newRig(t, Options{
		Root:      localRoot(t),
		Shortcuts: kh.sc,
		HostKey:   kh.hostKey,
		Keymap:    Keymap{Bind: map[string][]string{CmdComment: {"cmd-shift-M"}}},
	})
	r.open("a.go", Lines{From: 3, To: 3})
	r.ed.SetCapture(true)
	r.settle()

	var hostTook bool
	r.sf.on(func(c port.Client, h port.Host) {
		done := make(chan struct{})
		go func() {
			r.ed.SetCapture(false)
			close(done)
		}()
		<-done

		k := KeyPress{Code: 46, Chars: "m", Mods: primary() | ModShift}
		hostTook = r.sf.opts.HostKey != nil && r.sf.opts.HostKey(k)
		if !hostTook {
			c.Event(h, port.Stroke{Key: port.KeyRune, Rune: 'M', Mods: port.ModCmd | port.ModShift})
			c.Event(h, port.KeyRelease{Key: port.KeyRune, Rune: 'M'})
		}
	})
	r.settle()

	if hostTook {
		t.Fatalf("capture off: host unexpectedly took cmd-shift-M")
	}
	if p := r.ed.State().Pane; p != "comment" {
		t.Fatalf("capture off before frame: host-bound cmd-shift-M was dropped (pane %q; want \"comment\")", p)
	}
	r.sf.key(port.KeyEscape, 0)
	r.state("comment box closed", func(s State) bool { return s.Pane != "comment" })
}
