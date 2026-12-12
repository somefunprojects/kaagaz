package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// Promise 4 (No yank): Clicking in the file pane (to move the caret), clicking
// in the review pane, or scrolling while a host open is in flight is a use of
// the screen: the late-landing open must not yank the screen or caret away.
func TestZZRev4R96PointerClickAndScrollProtectScreen(t *testing.T) {
	files := map[string]string{
		"a.go": strings.Repeat("line\n", 80),
		"x.go": "x1\nx2\nx3\n",
	}

	t.Run("pointer click in file pane moves caret", func(t *testing.T) {
		w, g, s := gatedWorkspace(t, files)
		s.frame()
		gx := g.gate(w.cfg.Root + "/x.go")

		if err := w.Open(s.h, "x.go", &wire.LineRange{From: 2, To: 2}); err != nil {
			t.Fatal(err)
		}
		g.waitEntered(t, w.cfg.Root+"/x.go")

		// Click on line 3 in the file pane.
		pos := port.Point{
			X: w.fileRect().Min.X + 80,
			Y: w.fileRect().Min.Y + 2*w.th.RowHeight(w.th.Code) + 4,
		}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: pos, Clicks: 1})
		w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: pos})
		s.frame()

		close(gx)
		s.until("x.go loaded", func() bool { s.frame(); return !w.Loading() })
		s.settle()

		if w.Summary().File != "a.go" {
			t.Fatalf("late open yanked file from a.go to %q after pointer click in file pane", w.Summary().File)
		}
	})

	t.Run("pointer click in already-focused review pane", func(t *testing.T) {
		w, g, s := gatedWorkspace(t, files)
		s.frame()
		if !w.Run(s.h, CmdReviewPane) {
			t.Fatal("precondition: CmdReviewPane did not run")
		}
		s.frame()

		gx := g.gate(w.cfg.Root + "/x.go")
		if err := w.Open(s.h, "x.go", &wire.LineRange{From: 2, To: 2}); err != nil {
			t.Fatal(err)
		}
		g.waitEntered(t, w.cfg.Root+"/x.go")

		// Click in the review pane while it already has focus (w.kside unchanged).
		pos := port.Point{
			X: w.reviewRect().Min.X + 40,
			Y: w.reviewRect().Min.Y + 40,
		}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: pos, Clicks: 1})
		w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: pos})
		s.frame()

		close(gx)
		s.until("x.go loaded", func() bool { s.frame(); return !w.Loading() })
		s.settle()

		if f := w.Focus(); f != "review" {
			t.Fatalf("late open stole focus from review pane after pointer click: focus=%q, shown=%q", f, w.Summary().File)
		}
	})

	t.Run("scroll in file pane", func(t *testing.T) {
		w, g, s := gatedWorkspace(t, files)
		s.frame()
		gx := g.gate(w.cfg.Root + "/x.go")

		if err := w.Open(s.h, "x.go", &wire.LineRange{From: 2, To: 2}); err != nil {
			t.Fatal(err)
		}
		g.waitEntered(t, w.cfg.Root+"/x.go")

		pos := port.Point{X: w.fileRect().Min.X + 80, Y: w.fileRect().Min.Y + 40}
		w.Event(s.h, port.ScrollEvent{Pos: pos, Delta: port.Point{Y: 200}, Precise: true})
		s.frame()

		close(gx)
		s.until("x.go loaded", func() bool { s.frame(); return !w.Loading() })
		s.settle()

		if w.Summary().File != "a.go" {
			t.Fatalf("late open yanked file from a.go to %q after scroll in file pane", w.Summary().File)
		}
	})
}

// Promise 4 (No yank): Pressing a workspace command key while an input box
// (e.g. Find) is open closes the box and runs the command; that command must
// advance w.used so a pending host open does not yank what the command did.
func TestZZRev4R96CommandClosingInputBoxProtectsScreen(t *testing.T) {
	files := map[string]string{
		"a.go": "line1\nline2\nline3\n",
		"x.go": "x1\nx2\nx3\n",
	}
	w, g, s := gatedWorkspace(t, files)
	s.frame()
	gx := g.gate(w.cfg.Root + "/x.go")

	if err := w.Open(s.h, "x.go", &wire.LineRange{From: 2, To: 2}); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/x.go")

	if !w.Run(s.h, CmdFind) {
		t.Fatal("precondition: CmdFind did not run")
	}
	s.frame()

	// Press a workspace command key that closes Find and runs without switching
	// sides (CmdReviewReload, ctrl-alt-L).
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'l', Mods: port.ModCtrl | port.ModAlt})
	s.frame()
	if w.inp != nil {
		t.Fatal("precondition: CmdReviewReload should have closed Find box")
	}
	if !strings.Contains(w.Message(), "Reloading review") {
		t.Fatalf("precondition: CmdReviewReload did not run (msg=%q)", w.Message())
	}

	close(gx)
	s.until("x.go loaded", func() bool { s.frame(); return !w.Loading() })
	s.settle()

	if w.Summary().File != "a.go" {
		t.Fatalf("late open yanked a.go to %q after CmdReviewReload closed Find box", w.Summary().File)
	}
}

// Promise 4 (No yank): While the person's own open sets w.dropFor != nil,
// workspace commands (e.g. CmdToggleWrap) still run in w.key without advancing
// w.used at frame.go:423, so if the person's open is cancelled an earlier
// pending host open yanks the screen.
func TestZZRev4R96DropForDoesNotSuppressUseScreenOnCommand(t *testing.T) {
	files := map[string]string{
		"a.go": "a1\na2\n",
		"b.go": "b1\nb2\n",
		"x.go": "x1\nx2\n",
	}
	w, g, s := gatedWorkspace(t, files)
	s.frame()

	// Host asks to open x.go first.
	gx := g.gate(w.cfg.Root + "/x.go")
	if err := w.Open(s.h, "x.go", nil); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/x.go")

	// Person opens b.go via openFile (sets w.dropFor).
	gb := g.gate(w.cfg.Root + "/b.go")
	defer close(gb)
	w.openFile(s.h, w.cfg.Root+"/b.go", "b.go", false)
	g.waitEntered(t, w.cfg.Root+"/b.go")
	s.frame()
	if w.dropFor == nil {
		t.Fatal("precondition: w.dropFor should be set")
	}

	// Person runs a workspace command (CmdSave) via keystroke while b.go is opening.
	keys := w.keymap().Keys(CmdSave)
	if len(keys) == 0 {
		t.Fatal("precondition: no key bound to CmdSave")
	}
	w.Event(s.h, keys[0])
	s.frame()

	// Person cancels b.go with esc, then host's earlier x.go lands.
	w.Event(s.h, port.Stroke{Key: port.KeyEscape})
	s.frame()
	if !strings.Contains(w.Message(), "cancelled") {
		t.Fatalf("precondition: esc should cancel b.go (msg=%q)", w.Message())
	}

	close(gx)
	s.until("x.go loaded", func() bool { s.frame(); return !w.Loading() })
	s.settle()

	if w.Summary().File != "a.go" {
		t.Fatalf("earlier host open yanked a.go to %q after CmdSave while w.dropFor was set", w.Summary().File)
	}
}

// Promise 4 (No yank): When the person starts an open from Quick Open (which
// closes Quick Open and sets w.dropFor) and then opens Find while that open is
// still in flight, the open landing must not close the active input box.
func TestZZRev4R96QuickOpenOwnLoadDoesNotYankNewInputBox(t *testing.T) {
	files := map[string]string{
		"a.go": "a1\na2\n",
		"b.go": "b1\nb2\n",
	}
	w, g, s := gatedWorkspace(t, files)
	s.frame()
	gb := g.gate(w.cfg.Root + "/b.go")

	// Person starts opening b.go via openFile (as Quick Open Enter does after closeInput).
	w.openFile(s.h, w.cfg.Root+"/b.go", "b.go", true)
	g.waitEntered(t, w.cfg.Root+"/b.go")

	// Person opens Find while b.go is still reading.
	if !w.Run(s.h, CmdFind) {
		t.Fatal("precondition: CmdFind did not run")
	}
	s.frame()
	s.typeText("a1")
	if w.inp == nil || w.inp.kind != inputFind {
		t.Fatal("precondition: Find box should be open")
	}

	close(gb)
	s.until("b.go loaded", func() bool { s.frame(); return !w.Loading() })
	s.settle()

	if w.inp == nil || w.inp.kind != inputFind {
		t.Fatalf("b.go landing closed the active Find box (shown=%q, focus=%q)", w.Summary().File, w.Focus())
	}
}
