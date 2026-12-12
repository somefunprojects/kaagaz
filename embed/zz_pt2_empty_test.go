package embed

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// BIG: Headless through embed (LayoutSplit): closing the last file leaves
// paneLeft showing the empty state and focuses Review on paneRight. Clicking
// inside the empty left pane passes through emptyTakes (which short-circuits
// when !onEmpty()) and hits emptyTab.ed.Aim on the unpainted empty editor,
// displaying "Line changed or off screen — try again" and holding keys off.
func TestZZPt2EmbedTwoPaneClickEmptyPaneWhileReviewFocused(t *testing.T) {
	root := localRoot(t)
	r := newRig(t, Options{Root: root, Layout: LayoutSplit, Keymap: Keymap{Preset: PresetJetBrains}})
	r.sf.SetFrame(0, 0, 1200, 600)
	r.open("a.go", Lines{})
	r.settle()
	r.sf.Focus()
	r.settle()

	if err := r.ed.Run(CmdTabClose); err != nil {
		t.Fatal(err)
	}
	r.state("last file closed, review focused", func(s State) bool { return s.Path == "" && s.Pane == "review" })
	r.settle()

	// Click in the middle of the empty left pane (paneLeft is x in [0, ~600], y in [~60, ~560]).
	pt := port.Point{X: 200, Y: 300}
	r.sf.event(port.PointerEvent{Kind: port.PointerPress, Pos: pt, Button: port.ButtonPrimary, Clicks: 1})
	r.sf.event(port.PointerEvent{Kind: port.PointerRelease, Pos: pt, Button: port.ButtonPrimary, Clicks: 1})
	r.settle()

	if note := r.ed.State().Note; strings.Contains(note, "try again") {
		t.Fatalf("BIG: clicking empty pane in two-pane embed triggered R84 hold: note=%q state=%+v", note, r.ed.State())
	}
}

// SMALL: After closing the last file (and Review) to the empty state,
// CmdTabReopen is refused by emptyCmd when onEmpty() is true even though the
// closed file is on top of the reopen stack.
func TestZZPt2EmbedReopenLastClosedFileFromEmptyState(t *testing.T) {
	root := localRoot(t)
	r := newRig(t, Options{Root: root, Layout: LayoutFile, Keymap: Keymap{Preset: PresetJetBrains}})
	r.open("a.go", Lines{})
	r.settle()

	if err := r.ed.Run(CmdTabClose); err != nil {
		t.Fatal(err)
	}
	r.state("closed to review", func(s State) bool { return s.Path == "" && s.Pane == "review" })
	if err := r.ed.Run(CmdTabClose); err != nil {
		t.Fatal(err)
	}
	r.state("closed review to empty", func(s State) bool { return s.Path == "" && s.Pane == "file" })

	if err := r.ed.Run(ui.CmdTabReopen); err != nil {
		t.Fatal(err)
	}
	r.settle()

	if s := r.ed.State(); s.Path != "a.go" {
		t.Fatalf("SMALL: CmdTabReopen from empty state did not reopen a.go (state=%+v)", s)
	}
}
