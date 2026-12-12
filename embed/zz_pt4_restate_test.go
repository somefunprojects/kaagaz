package embed

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// TestZZPt4RestateServeCancelledBeforeBindLeavesPendingSearch restates
// TestZZPt4ServeCancelledBeforeBindLeavesPendingSearch (skipped in zz_skips_test.go):
// the original called r.settle() (~120 ms) before sending cmd-shift-F without
// waiting for e.ready, Focus, or EmptyShown, dropping the key under load when
// ws == nil or !emptyUp(). Each step waits on readiness; asserts are unchanged.
func TestZZPt4RestateServeCancelledBeforeBindLeavesPendingSearch(t *testing.T) {
	root := localRoot(t)
	baseWrite(t, root, "a.go", "package a\n\nfunc needleOne() int { return 1 }\n")

	for i := range 20 {
		r := newRig(t, Options{Root: root, Layout: LayoutFile, Keymap: Keymap{Preset: PresetJetBrains}})
		<-r.ed.ready
		r.sf.Focus()
		r.saw(EvFocus)
		r.state("focused", func(s State) bool { return s.Focused })
		waitFor(t, "empty state shown", func() bool {
			var ok bool
			r.onWS(func(ws *ui.Workspace, _ port.Host) { ok = ws.EmptyShown() })
			return ok
		})

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := r.ed.Serve(ctx, inproc.Listen("zz-pt4-restate-canceled"), ServeOptions{Lookups: LookupIndex}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "serve exited", func() bool {
			r.ed.mu.Lock()
			defer r.ed.mu.Unlock()
			return r.ed.lookupsBound
		})

		r.sf.spec("cmd-shift-F")
		r.state("search open", func(s State) bool { return s.Pane == "search" })
		r.typeOK("needle")
		r.sf.key(port.KeyEnter, 0)

		var got string
		waitFor(t, "no lookup service", func() bool {
			r.onWS(func(ws *ui.Workspace, _ port.Host) {
				got = ws.FindCount()
			})
			return strings.Contains(got, "no lookup service")
		})
		r.closeNow()
		if got != "Search unavailable: no lookup service" {
			t.Fatalf("round %d: cancelled Serve left pendingSearch installed: FindCount=%q, want %q",
				i, got, "Search unavailable: no lookup service")
		}
	}
}
