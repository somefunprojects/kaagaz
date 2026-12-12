package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Three of the Save stream's reviewer tests (wip/save/cmds-after-r1
// 3cf609084, ui/zz_cmdsafter_r1_swallowed_test.go), each with the
// KeyRelease the editor's macOS surface now sends (t3/key-true-release):
// one line added after each chord's press, where the hand lets go of the
// key (under Cmd), and nothing else changed. They guard that ui, given a
// true KeyRelease, lets the next deliberate press through.

// BIG (on editor, missed by this branch; ui/modal.go:65, ui/closemodal.go:250-257,
// ui/frame.go:533-536):
// Answering Save all with cmd-S when a file fails to save (read-only, disk
// conflict, mid-save agent edit, or joined MayClose) leaves the close modal
// open without calling endModal. On macOS (or Linux/Windows when Ctrl is let go
// before S), no KeyRelease arrives, so w.keyDown and w.modalHeld stay true for
// cmd-S and every subsequent deliberate cmd-S retry in the modal is swallowed.
func TestZZCmdsAfterR1FailedSaveAllCmdSRetrySwallowedWithKeyRelease(t *testing.T) {
	w, s, top := dirtyTabs(t, []string{"a.go", "ro/r.go"}, "a.go", "ro/r.go")
	ro := filepath.Join(top, "ro")
	if err := os.Chmod(filepath.Join(ro, "r.go"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(ro, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(ro, 0o755)
		_ = os.Chmod(filepath.Join(ro, "r.go"), 0o644)
	})
	if w.MayClose() {
		t.Fatal("premise: MayClose returned true with dirty files")
	}
	s.frame()

	// Answer Save all with cmd-S, releasing cmd with no KeyRelease (macOS).
	w.Event(s.h, port.Stroke{Key: port.KeyNone, Mods: port.ModCmd})
	s.key("cmd-S")
	w.Event(s.h, port.KeyRelease{Key: port.KeyRune, Rune: 'S'}) // let go under Cmd
	w.Event(s.h, port.Stroke{Key: port.KeyNone, Mods: 0})
	s.settle()
	if !w.CloseModalOpen() || disk(t, top, "ro/r.go") != "one\ntwo\n" {
		t.Fatalf("premise: expected modal still open over read-only r.go: open=%v disk=%q", w.CloseModalOpen(), disk(t, top, "ro/r.go"))
	}

	// File becomes writable; user deliberately presses cmd-S again to retry Save all.
	if err := os.Chmod(ro, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(ro, "r.go"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Event(s.h, port.Stroke{Key: port.KeyNone, Mods: port.ModCmd})
	s.key("cmd-S")
	w.Event(s.h, port.KeyRelease{Key: port.KeyRune, Rune: 'S'}) // let go under Cmd
	w.Event(s.h, port.Stroke{Key: port.KeyNone, Mods: 0})
	s.settle()
	if w.CloseModalOpen() || disk(t, top, "ro/r.go") != "xone\ntwo\n" {
		t.Fatalf("deliberate cmd-S retry in close modal was swallowed after failed Save all (no KeyRelease): open=%v disk=%q",
			w.CloseModalOpen(), disk(t, top, "ro/r.go"))
	}
}

// BIG (on editor, missed by this branch; ui/closemodal.go:165, ui/frame.go:533-536):
// Pressing cmd-S (or cmd-D) in the editor and releasing it on macOS (or letting
// go of Ctrl first on Linux/Windows) leaves w.keyDown=true with w.heldKey=cmd-S
// (or cmd-D). When the close modal then opens via window close / Dock quit /
// host RequestClose (MayClose), OpenCloseModal sets w.modalHeld=w.keyDown (true),
// swallowing the user's first deliberate cmd-S (or cmd-D) answer in the modal.
func TestZZCmdsAfterR1EditorChordThenMayCloseSwallowsModalAnswerWithKeyRelease(t *testing.T) {
	t.Run("cmd-S", func(t *testing.T) {
		r := newAnswerRig(t, []string{"a.go", "b.go"}, "a.go", "b.go")
		// Save b.go in the editor with cmd-S; release with no KeyRelease (macOS).
		r.mods(port.ModCmd)
		r.down("cmd-S")
		r.up("cmd-S") // let go under Cmd
		r.mods(0)
		r.s.until("b.go saved", func() bool { return !slices.Contains(r.w.Dirty(), "b.go") })
		if !slices.Contains(r.w.Dirty(), "a.go") {
			t.Fatal("premise: a.go should still be dirty")
		}
		// Window close / Dock quit opens close prompt for remaining dirty a.go.
		if r.w.MayClose() {
			t.Fatal("premise: MayClose returned true with dirty a.go")
		}
		r.frame()
		if !r.w.CloseModalOpen() {
			t.Fatal("premise: close modal did not open")
		}
		// User deliberately presses cmd-S in the close modal to Save all.
		r.mods(port.ModCmd)
		r.down("cmd-S")
		r.up("cmd-S") // let go under Cmd
		r.mods(0)
		r.s.settle()
		if r.w.CloseModalOpen() || disk(t, r.top, "a.go") != "xone\ntwo\n" {
			t.Fatalf("deliberate cmd-S in close modal was swallowed after earlier editor cmd-S (no KeyRelease): open=%v disk=%q",
				r.w.CloseModalOpen(), disk(t, r.top, "a.go"))
		}
	})

	t.Run("cmd-D", func(t *testing.T) {
		r := newAnswerRig(t, []string{"a.go", "b.go"}, "a.go", "b.go")
		// User presses cmd-D in the editor (select next / duplicate), releases with no KeyRelease.
		r.mods(port.ModCmd)
		r.down("cmd-D")
		r.up("cmd-D") // let go under Cmd
		r.mods(0)
		r.s.settle()
		if r.w.MayClose() {
			t.Fatal("premise: MayClose returned true with dirty files")
		}
		r.frame()
		// User deliberately presses cmd-D in the close modal to Discard all.
		r.mods(port.ModCmd)
		r.down("cmd-D")
		r.up("cmd-D") // let go under Cmd
		r.mods(0)
		r.s.settle()
		if r.w.CloseModalOpen() {
			t.Fatal("deliberate cmd-D Discard all in close modal was swallowed after earlier editor cmd-D (no KeyRelease)")
		}
	})
}

// BIG (on editor, missed by this branch; ui/frame.go:539-547):
// Every non-modal keySurface() (Find/input slot, comment box, right-click menu,
// Keys tab) records w.enterHeld=true in heldKeyEvent when closed by a cmd/ctrl
// chord, and never clears it on close. Because macOS drops KeyRelease for cmd
// chords (and Gio drops bare-letter KeyRelease when cmd/ctrl is released first
// on all platforms), the user's next deliberate press of that key in the editor
// is silently swallowed.
func TestZZCmdsAfterR1OtherSurfacesSwallowNextChordAfterCloseWithKeyRelease(t *testing.T) {
	t.Run("find box closed by cmd-W", func(t *testing.T) {
		r := newAnswerRig(t, []string{"a.go", "b.go", "c.go"})
		// Open Find on clean c.go.
		r.mods(port.ModCmd)
		r.down("cmd-F")
		r.up("cmd-F") // let go under Cmd
		r.mods(0)
		r.frame()
		if r.w.inp == nil {
			t.Fatal("premise: find box did not open")
		}
		// Close clean c.go via cmd-W while Find is open (closes Find + c.go); no KeyRelease.
		r.mods(port.ModCmd)
		r.down("cmd-W")
		r.up("cmd-W") // let go under Cmd
		r.mods(0)
		r.s.settle()
		if r.w.inp != nil || r.w.tabs["c.go"] != nil {
			t.Fatalf("premise: cmd-W did not close find and c.go: inp=%v c=%v", r.w.inp != nil, r.w.tabs["c.go"] != nil)
		}
		// Deliberately press cmd-W again to close clean b.go.
		r.mods(port.ModCmd)
		r.down("cmd-W")
		r.up("cmd-W") // let go under Cmd
		r.mods(0)
		r.s.settle()
		if r.w.tabs["b.go"] != nil {
			t.Fatal("deliberate cmd-W was swallowed after cmd-W closed Find and c.go (no KeyRelease)")
		}
	})

	t.Run("comment box submitted by cmd-Enter let go under cmd", func(t *testing.T) {
		w := keymapWorkspace(t, nil)
		s := newSurface(t, w)
		s.settle()
		if err := s.driver().GoTo("Point"); err != nil {
			t.Fatal(err)
		}
		w.Run(s.h, CmdComment)
		s.settle()
		s.driver().Type("note")
		// Submit with cmd-Enter; Enter let go while Cmd is still down (macOS AppKit drops KeyRelease).
		w.Event(s.h, port.Stroke{Key: port.KeyNone, Mods: port.ModCmd})
		w.Event(s.h, port.Stroke{Key: port.KeyEnter, Mods: port.ModCmd})
		w.Event(s.h, port.KeyRelease{Key: port.KeyEnter}) // let go under Cmd, as the comment says
		w.Event(s.h, port.Stroke{Key: port.KeyNone, Mods: 0})
		s.settle()
		if w.comp != nil {
			t.Fatal("premise: comment box did not close")
		}
		before := strings.Count(w.cur.ed.Text(), "\n")
		// Deliberate plain Enter in editor.
		w.Event(s.h, port.Stroke{Key: port.KeyEnter})
		s.settle()
		if got := strings.Count(w.cur.ed.Text(), "\n"); got != before+1 {
			t.Fatalf("deliberate Enter in editor was swallowed after cmd-Enter closed comment box (no KeyRelease): lines %d, want %d", got, before+1)
		}
	})

	t.Run("right-click menu dismissed by cmd-S", func(t *testing.T) {
		r := newDefRig(t)
		r.typeText("x")
		r.frame()
		if !slices.Contains(r.w.Dirty(), r.w.cur.path) {
			t.Fatal("premise: file not dirty")
		}
		r.rpress(r.point("Helper"))
		r.frame()
		if r.menu() == nil {
			t.Fatal("premise: right-click menu did not open")
		}
		// First cmd-S dismisses the right-click menu without saving; no KeyRelease (macOS).
		r.w.Event(r.h, port.Stroke{Key: port.KeyNone, Mods: port.ModCmd})
		r.key("cmd-S")
		r.w.Event(r.h, port.KeyRelease{Key: port.KeyRune, Rune: 'S'}) // let go under Cmd
		r.w.Event(r.h, port.Stroke{Key: port.KeyNone, Mods: 0})
		r.frame()
		if r.menu() != nil {
			t.Fatal("premise: cmd-S did not close menu")
		}
		// Second deliberate cmd-S to actually save the file.
		r.w.Event(r.h, port.Stroke{Key: port.KeyNone, Mods: port.ModCmd})
		r.key("cmd-S")
		r.w.Event(r.h, port.KeyRelease{Key: port.KeyRune, Rune: 'S'}) // let go under Cmd
		r.w.Event(r.h, port.Stroke{Key: port.KeyNone, Mods: 0})
		r.settle()
		if slices.Contains(r.w.Dirty(), r.w.cur.path) {
			t.Fatal("deliberate cmd-S was swallowed after cmd-S dismissed the right-click menu (no KeyRelease)")
		}
	})

	t.Run("keys tab closed by cmd-W", func(t *testing.T) {
		r := newAnswerRig(t, []string{"a.go", "b.go"})
		r.w.openKeys(r.h)
		r.frame()
		if r.w.keysFocused() == nil {
			t.Fatal("premise: Keys tab does not have focus")
		}
		// Close Keys tab with cmd-W; no KeyRelease (macOS).
		r.mods(port.ModCmd)
		r.down("cmd-W")
		r.up("cmd-W") // let go under Cmd
		r.mods(0)
		r.s.settle()
		if r.w.keysFocused() != nil {
			t.Fatal("premise: cmd-W did not close Keys tab")
		}
		// Deliberately press cmd-W again to close clean b.go.
		r.mods(port.ModCmd)
		r.down("cmd-W")
		r.up("cmd-W") // let go under Cmd
		r.mods(0)
		r.s.settle()
		if r.w.tabs["b.go"] != nil {
			t.Fatal("deliberate cmd-W was swallowed after cmd-W closed Keys tab (no KeyRelease)")
		}
	})
}
