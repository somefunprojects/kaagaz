package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// TestZZRev1MdAimXInWorkspace: when an edit on another line shifts a wrapped
// markdown line's rows (so Aim returns a new X as well as Y), a click in the
// workspace must land on the character under the pointer, not at the old X.
func TestZZRev1MdAimXInWorkspace(t *testing.T) {
	line := "> > > - [x] " + strings.Repeat("ab ", 60)
	src := "intro\n\n" + line + "\n"
	w, _, s := newMemWorkspace(t, map[string]string{"note.md": src}, "note.md", nil)
	s.settle()
	w.FileEditor().Wrap = true
	s.size = port.Point{X: 500, Y: 400}
	s.frame()
	s.frame()

	// Find a point on row 1 (continuation row) of line 2 inside the file pane.
	r := w.fileRect()
	ed := w.FileEditor()
	p := port.Point{X: r.Min.X + 180, Y: r.Min.Y + 3*w.th.RowHeight(w.th.Code) + 5}
	local := port.Point{X: p.X - r.Min.X, Y: p.Y - r.Min.Y}

	// Oracle: what offset does clicking at p hit on the painted frame?
	w2, _, s2 := newMemWorkspace(t, map[string]string{"note.md": src}, "note.md", nil)
	s2.settle()
	w2.FileEditor().Wrap = true
	s2.size = port.Point{X: 500, Y: 400}
	s2.frame()
	s2.frame()
	s2.click(p, 1)
	s2.frame()
	want := w2.FileEditor().Selections().Main().Head

	// Now an agent inserts a fenced code block above line 2, changing line 2's
	// markdown hang/wrap before the next frame.
	if _, err := ed.AgentReplace(0, 0, "```\n"); err != nil {
		t.Fatal(err)
	}
	to, ok := ed.Aim(local)
	if !ok {
		t.Fatalf("Aim refused: %v", local)
	}
	if dx := to.X - local.X; dx > -20 && dx < 20 {
		t.Fatalf("setup: Aim X shift too small (local=%v to=%v)", local, to)
	}

	s.click(p, 1)
	s.frame()
	got := ed.Selections().Main().Head - len("```\n")
	if got != want {
		t.Fatalf("workspace click landed at %d (%q), want %d (%q) (Aim returned to.X=%v from local.X=%v)",
			got, src[max(0, got):min(len(src), got+10)],
			want, src[max(0, want):min(len(src), want+10)], to.X, local.X)
	}
}

// TestZZRev1MdMenuAimXInWorkspace: same as above, for a right-click (menuPress).
func TestZZRev1MdMenuAimXInWorkspace(t *testing.T) {
	line := "> > > - [x] " + strings.Repeat("ab ", 60)
	src := "intro\n\n" + line + "\n"
	w, _, s := newMemWorkspace(t, map[string]string{"note.md": src}, "note.md", nil)
	s.settle()
	w.FileEditor().Wrap = true
	s.size = port.Point{X: 500, Y: 400}
	s.frame()
	s.frame()

	r := w.fileRect()
	ed := w.FileEditor()
	p := port.Point{X: r.Min.X + 180, Y: r.Min.Y + 3*w.th.RowHeight(w.th.Code) + 5}
	local := port.Point{X: p.X - r.Min.X, Y: p.Y - r.Min.Y}

	w2, _, s2 := newMemWorkspace(t, map[string]string{"note.md": src}, "note.md", nil)
	s2.settle()
	w2.FileEditor().Wrap = true
	s2.size = port.Point{X: 500, Y: 400}
	s2.frame()
	s2.frame()
	s2.rclick(p)
	want := w2.FileEditor().Selections().Main().Head

	if _, err := ed.AgentReplace(0, 0, "```\n"); err != nil {
		t.Fatal(err)
	}
	to, ok := ed.Aim(local)
	if !ok || to.X == local.X {
		t.Skipf("setup: Aim ok=%v to.X=%v local.X=%v", ok, to.X, local.X)
	}

	s.rclick(p)
	got := ed.Selections().Main().Head - len("```\n")
	if got != want {
		t.Fatalf("workspace right-click landed at %d, want %d", got, want)
	}
}

func TestZZRev1MdDropdownSecondClickAndKeys(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	s.caretTo(5)
	s.pressDecl()
	if !w.dropdown.open() {
		t.Fatal("setup: outline not open")
	}

	// Escape closes the dropdown without moving the caret.
	before := fmt.Sprint(w.FileEditor().Selections().Main())
	w.Event(s.h, port.Stroke{Key: port.KeyEscape})
	s.frame()
	if w.dropdown.open() || fmt.Sprint(w.FileEditor().Selections().Main()) != before {
		t.Fatalf("Escape: open=%v sel=%v", w.dropdown.open(), w.FileEditor().Selections().Main())
	}

	// After closing, a click inside the old dropR area (now visible) works normally.
	s.pressDecl()
	dropMid := port.Point{X: w.lay.dropR.Min.X + 20, Y: w.lay.dropR.Min.Y + 20}
	s.click(s.outsideDrop(), 1)
	s.frame()
	if w.dropdown.open() {
		t.Fatal("outside click did not close")
	}
	s.click(dropMid, 1)
	s.frame()
	if got := fmt.Sprint(w.FileEditor().Selections().Main()); got == before {
		t.Fatalf("second click at %v after closing did not move caret (still %v)", dropMid, got)
	}
}
