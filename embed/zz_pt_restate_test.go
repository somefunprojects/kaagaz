package embed

import (
	"context"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// TestZZPtRestateResultsTypingFromEmptyStateSearch restates
// TestZZPtResultsTypingFromEmptyStateSearch (skipped in zz_skips_test.go):
// the original called r.settle() without waiting for e.ready, Focus,
// EmptyShown, search open, a focused results item, composing, or composer text.
// Each step waits on readiness; asserts are unchanged.
func TestZZPtRestateResultsTypingFromEmptyStateSearch(t *testing.T) {
	root := localRoot(t)
	baseWrite(t, root, "a.go", "package a\n\nfunc needleOne() int {\n\treturn 1\n}\n")
	baseWrite(t, root, "b.go", "package a\n\nfunc needleTwo() int {\n\treturn 2\n}\n")
	r := newRig(t, Options{Root: root, Layout: LayoutFile, Keymap: Keymap{Preset: PresetJetBrains}})
	if err := r.ed.Serve(context.Background(), inproc.Listen("zz-pt-restate-search-type"), ServeOptions{Lookups: LookupIndex}); err != nil {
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

	// cmd-shift-F from empty state -> Results tab.
	r.sf.spec("cmd-shift-F")
	r.state("search open", func(s State) bool { return s.Pane == "search" })
	r.typeOK("needle")
	r.sf.key(port.KeyEnter, 0)
	r.state("results shown", func(s State) bool { return s.Pane == "results" })
	waitFor(t, "results caret", func() bool {
		var itemFocused bool
		r.onWS(func(ws *ui.Workspace, _ port.Host) {
			if l := ws.MultibufferList(); l != nil {
				id, _ := l.Focused()
				itemFocused = id != 0
			}
		})
		st := r.ed.State()
		return itemFocused && st.Pane == "results" && st.CaretIn == "results"
	})

	// Open a comment box on the focused result line and type through TextInput.
	r.sf.spec("ctrl-alt-C")
	waitFor(t, "comment box open", func() bool {
		var ok bool
		r.onWS(func(ws *ui.Workspace, _ port.Host) { ok = ws.Composing() })
		return ok
	})

	var composing bool
	r.onWS(func(ws *ui.Workspace, _ port.Host) {
		composing = ws.Composing()
	})
	if !composing {
		t.Fatalf("setup: comment box did not open on Results line (note=%q)", r.ed.State().Note)
	}
	r.typeOK("check needle")
	waitFor(t, "composer text", func() bool {
		var got string
		r.onWS(func(ws *ui.Workspace, _ port.Host) { got, _ = ws.ComposerText() })
		return got == "check needle"
	})

	var got string
	r.onWS(func(ws *ui.Workspace, _ port.Host) {
		got, _ = ws.ComposerText()
	})
	if got != "check needle" {
		t.Fatalf("BIG: typing in comment box on empty-state search Results dropped text: got %q, want %q", got, "check needle")
	}
}
