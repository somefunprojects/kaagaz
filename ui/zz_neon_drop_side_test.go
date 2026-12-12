package ui

import (
	"slices"
	"strings"
	"testing"
)

// Switching focus to the other side (cmd-alt-\) while the outline dropdown is
// open leaves the first file's outline open under the second file's header.
// On a non-Go file (.txt), the outline dropdown is shown for a non-Go file and
// clicking a row claims "the file is too big for it now"; on another Go file
// with a matching declaration name, clicking a row jumps in the wrong file.
func TestZZNeonOutlineDropdownClosesOnOtherSide(t *testing.T) {
	t.Run("non-Go file in other side", func(t *testing.T) {
		w, _, s := newOutline(t, outlineGo)
		s.load("n.txt")
		if err := w.Open(s.h, "n.txt", nil); err != nil {
			t.Fatal(err)
		}
		s.settle()
		// Move n.txt to the second side, then focus a.go in the first side.
		w.Run(s.h, CmdTabToSecond)
		s.settle()
		w.otherSide(s.h)
		s.settle()
		if w.Summary().File != "a.go" {
			t.Fatalf("expected a.go focused, got %q", w.Summary().File)
		}

		// Open a.go's outline dropdown.
		s.caretTo(5)
		s.pressDecl()
		if !w.dropdown.open() || !slices.Contains(s.dropTexts(), "func Width") {
			t.Fatalf("outline did not open on a.go: open=%v texts=%q", w.dropdown.open(), s.dropTexts())
		}

		// Switch focus to the other side (n.txt) via cmd-alt-\ (otherSide).
		w.otherSide(s.h)
		s.settle()
		if w.Summary().File != "n.txt" {
			t.Fatalf("expected n.txt focused, got %q", w.Summary().File)
		}
		if w.dropdown.open() {
			t.Fatalf("a.go's outline dropdown stayed open under non-Go file %q (rows=%q, painted=%v)",
				w.Summary().File, s.dropTexts(), s.shows("func Width"))
		}
	})

	t.Run("another Go file in other side", func(t *testing.T) {
		w, _, s := newOutline(t, outlineGo)
		s.load("b.go")
		if err := w.Open(s.h, "b.go", nil); err != nil {
			t.Fatal(err)
		}
		s.settle()
		w.Run(s.h, CmdTabToSecond)
		s.settle()
		w.otherSide(s.h)
		s.settle()

		s.caretTo(5)
		s.pressDecl()
		if !w.dropdown.open() {
			t.Fatal("outline did not open on a.go")
		}

		// Switch focus to b.go in the other side.
		w.otherSide(s.h)
		s.settle()
		if w.Summary().File != "b.go" {
			t.Fatalf("expected b.go focused, got %q", w.Summary().File)
		}
		if w.dropdown.open() {
			// Clicking a row in a.go's stale dropdown jumps inside b.go.
			s.click(s.rowAt("func Last"), 1)
			s.frame()
			t.Fatalf("a.go's outline stayed open on b.go; clicking it moved b.go caret to line %d (%q)",
				s.caretLine(), strings.TrimSpace(w.FileEditor().TextView().Text.Line(s.caretLine()).String()))
		}
	})
}
