package embed

import (
	"context"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// TestZZPt2RestateEmbedJetBrainsAltTabTrapsOnEmptyPane restates
// TestZZPt2EmbedJetBrainsAltTabTrapsOnEmptyPane (skipped in zz_skips_test.go):
// the original called r.settle() (~120 ms) before sending cmd-shift-F without
// waiting for e.ready, Focus, or EmptyShown, dropping the key under load when
// ws == nil or !emptyUp(). Each step waits on readiness; asserts are unchanged.
func TestZZPt2RestateEmbedJetBrainsAltTabTrapsOnEmptyPane(t *testing.T) {
	root := localRoot(t)
	baseWrite(t, root, "a.go", "package a\n\nfunc needleOne() int {\n\treturn 1\n}\n")
	baseWrite(t, root, "b.go", "package a\n\nfunc needleTwo() int {\n\treturn 2\n}\n")
	r := newRig(t, Options{Root: root, Layout: LayoutFile, Keymap: Keymap{Preset: PresetJetBrains}})
	if err := r.ed.Serve(context.Background(), inproc.Listen("zz-pt2-restate-alttab"), ServeOptions{Lookups: LookupIndex}); err != nil {
		t.Fatal(err)
	}
	<-r.ed.ready
	r.sf.Focus()
	r.saw(EvFocus)
	r.state("focused", func(s State) bool { return s.Focused })
	waitFor(t, "empty state shown", func() bool {
		var ok bool
		r.onWS(func(ws *ui.Workspace, _ port.Host) { ok = ws.EmptyShown() })
		return ok
	})

	// Search from empty state -> Results tab opens on paneRight beside Review (paneLeft holds emptyTab).
	r.sf.spec("cmd-shift-F")
	r.state("search open", func(s State) bool { return s.Pane == "search" })
	r.typeOK("needle")
	r.sf.key(port.KeyEnter, 0)
	r.state("results shown", func(s State) bool { return s.Pane == "results" })

	// Press JetBrains Switch pane (alt-tab -> CmdOtherSide).
	r.sf.spec("alt-tab")
	r.onWS(func(ws *ui.Workspace, _ port.Host) {})

	var emptyShown bool
	r.onWS(func(ws *ui.Workspace, _ port.Host) {
		emptyShown = ws.EmptyShown()
	})
	if emptyShown || r.ed.State().Pane == "file" {
		t.Fatalf("BIG: JetBrains alt-tab from empty-state Results trapped focus on empty pane (emptyShown=%v pane=%q keysSide=%d)",
			emptyShown, r.ed.State().Pane, r.keysSide())
	}
}
