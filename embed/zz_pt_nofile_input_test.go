package embed

import (
	"context"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// BIG (R95 / Promise 3): In one-pane mode, closing a dirty last file held by a
// Results tab leaves the dirty buffer open with w.noFile restored; running
// cmd-shift-F from Review puts a second Results tab on paneLeft beside w.noFile,
// and closing that Results tab falls back to the placeholder (onPlaceholder==true)
// while dirty a.go is still held. RequestClose opens the close modal over the
// empty state, where emptyTakes swallows Esc and clicks so the modal is stuck.
func TestZZPtCloseModalStuckOverEmptyStateWithDirtyHeldFile(t *testing.T) {
	root := localRoot(t)
	baseWrite(t, root, "a.go", "package a\n\nfunc needleA() int {\n\treturn 1\n}\n")
	baseWrite(t, root, "b.go", "package a\n\nfunc needleB() int {\n\treturn 2\n}\nfunc otherB() {}\n")
	baseWrite(t, root, "c.go", "package a\n\nfunc otherC() {}\n")

	r := newRig(t, Options{Root: root, Layout: LayoutFile, Keymap: Keymap{Preset: PresetJetBrains}})
	if err := r.ed.Serve(context.Background(), inproc.Listen("zz-pt-modal-stuck"), ServeOptions{Lookups: LookupIndex}); err != nil {
		t.Fatal(err)
	}
	r.open("a.go", Lines{})
	r.settle()

	// Search "needle" while clean so Results on paneRight holds a.go and b.go.
	r.sf.spec("cmd-shift-F")
	r.settle()
	r.typeOK("needle")
	r.sf.key(port.KeyEnter, 0)
	r.state("first results shown", func(s State) bool { return s.Pane == "results" })
	r.settle()

	// Switch back to a.go, make it dirty, then close it: held by Results, so it closes
	// without prompting, restoring w.noFile while dirty a.go stays held on paneRight.
	r.open("a.go", Lines{})
	r.settle()
	r.typeOK("// dirty\n")
	r.state("a.go dirty", func(s State) bool { return s.Dirty })
	if err := r.ed.Run(CmdTabClose); err != nil {
		t.Fatal(err)
	}
	r.state("a.go closed, paneRight shown, still dirty", func(s State) bool {
		return s.Path == "" && s.Pane == "results" && s.Dirty
	})

	// Switch to Review on paneRight, then search "other" (in clean b.go & c.go) ->
	// second Results opens on paneLeft beside w.noFile.
	if err := r.ed.Run(CmdReviewPane); err != nil {
		t.Fatal(err)
	}
	r.state("review shown", func(s State) bool { return s.Pane == "review" })
	r.sf.spec("cmd-shift-F")
	r.settle()
	r.typeOK("other")
	r.sf.key(port.KeyEnter, 0)
	r.state("second results shown", func(s State) bool { return s.Pane == "results" })
	r.settle()

	// Close the second Results tab on paneLeft -> falls back to placeholder (onPlaceholder==true).
	if err := r.ed.Run(CmdTabClose); err != nil {
		t.Fatal(err)
	}
	r.state("on empty state with dirty file still held", func(s State) bool {
		return s.Path == "" && s.Pane == "file" && s.Dirty
	})
	r.settle()

	// RequestClose opens the close modal over the empty state.
	r.ed.RequestClose()
	waitFor(t, "close modal open", func() bool {
		open := false
		r.onWS(func(ws *ui.Workspace, _ port.Host) { open = ws.CloseModalOpen() })
		return open
	})
	r.settle()

	// Pressing Esc must cancel and dismiss the close modal.
	r.sf.key(port.KeyEscape, 0)
	r.settle()
	var stillOpen bool
	r.onWS(func(ws *ui.Workspace, _ port.Host) { stillOpen = ws.CloseModalOpen() })
	if stillOpen {
		t.Fatal("BIG: close modal over empty state ignored Esc (emptyTakes swallowed the key)")
	}
}
