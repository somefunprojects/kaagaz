package embed

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// BIG (R89): Closing the last file and closing Review saves review:false with
// an empty tab list, but on restart embed/embed.go skips reopen when len(tabs)==0,
// so PutSides never runs: Review resurrects open and a subsequent close overwrites
// session.json with review:true.
func TestZZPtSessionRestorePreservesClosedReviewAfterLastClose(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir, Layout: LayoutFile, Keymap: Keymap{Preset: PresetJetBrains}})
	r.open("a.go", Lines{})
	r.settle()

	// Close the last file -> focus moves to Review.
	if err := r.ed.Run(CmdTabClose); err != nil {
		t.Fatal(err)
	}
	r.state("last file closed", func(s State) bool { return s.Path == "" && s.Pane == "review" })

	// Close Review -> empty state, review closed.
	if err := r.ed.Run(CmdTabClose); err != nil {
		t.Fatal(err)
	}
	r.state("review closed to empty", func(s State) bool { return s.Path == "" && s.Pane == "file" })
	var revClosed bool
	r.onWS(func(ws *ui.Workspace, _ port.Host) {
		revClosed = ws.LayoutState().ReviewClosed
	})
	if !revClosed {
		t.Fatal("setup: review not closed before sleep/close")
	}
	r.closeNow()

	if m := rawSession(t, dir); m["review"] != false {
		t.Fatalf("saved session did not record closed review: %v", m)
	}

	// Reopen on the same StateDir: closed review must stay closed (R89).
	r2 := newRig(t, Options{Root: root, StateDir: dir, Layout: LayoutFile, Keymap: Keymap{Preset: PresetJetBrains}})
	r2.reopened()
	r2.settle()
	var revClosed2 bool
	r2.onWS(func(ws *ui.Workspace, _ port.Host) {
		revClosed2 = ws.LayoutState().ReviewClosed
	})
	if !revClosed2 {
		t.Fatalf("BIG: closed Review resurrected open on restart after closing last file (saved review:false, got ReviewClosed=%v)", revClosed2)
	}
}

// BIG (R89): Closing the last file with Review open focuses Review (focus:1) and
// saves focus:1, review:true with empty tabs. On restart, embed/embed.go skips
// reopen when len(tabs)==0, so PutKeysSide(1) never runs: the editor reopens on
// the empty state instead of Review, and closing again overwrites focus to 0.
func TestZZPtSessionRestorePreservesReviewFocusAfterLastClose(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir, Layout: LayoutFile, Keymap: Keymap{Preset: PresetJetBrains}})
	r.open("a.go", Lines{})
	r.settle()

	if err := r.ed.Run(CmdTabClose); err != nil {
		t.Fatal(err)
	}
	r.state("last file closed to review", func(s State) bool { return s.Path == "" && s.Pane == "review" })
	waitFor(t, "keys in review side", func() bool { return r.keysSide() == 1 })
	r.closeNow()

	if m := rawSession(t, dir); m["focus"] != float64(1) {
		t.Fatalf("saved session lost review focus: %v", m)
	}

	r2 := newRig(t, Options{Root: root, StateDir: dir, Layout: LayoutFile, Keymap: Keymap{Preset: PresetJetBrains}})
	r2.reopened()
	r2.settle()
	if got := r2.keysSide(); got != 1 {
		t.Fatalf("BIG: restart after closing last file with Review focused came back on side %d (Pane=%q), want side 1 (review)", got, r2.ed.State().Pane)
	}
}
