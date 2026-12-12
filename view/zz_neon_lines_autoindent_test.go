package view

import (
	"testing"
)

// Promise 1 & R87: insertLineBelow / insertLineAbove opens a line "with
// enter's indent", and the editor's own indent goes when the caret leaves
// the line. Pressing insertLineBelow twice (or Enter then insertLineBelow /
// insertLineAbove) on an indented line must not leave orphan auto-indent
// whitespace behind on the abandoned blank line.
func TestZZNeonLinesInsertLineLeavesAutoIndent(t *testing.T) {
	t.Run("insertLineBelow twice", func(t *testing.T) {
		x := lineHarness(t, "a.go", "\tfunc f() {\n\t\tx|\n\t}\n")
		x.do("edit.insertLineBelow")
		x.do("edit.insertLineBelow")
		x.do("cursor.lineUp")
		x.do("cursor.lineUp")
		want := "\tfunc f() {\n\t\tx\n\n\n\t}\n"
		if got := x.text(); got != want {
			t.Errorf("two insertLineBelow then arrow away left orphan indent:\n got %q\nwant %q", got, want)
		}
	})

	t.Run("enter then insertLineAbove", func(t *testing.T) {
		x := lineHarness(t, "a.go", "\tfunc f() {\n\t\tx|\n\t}\n")
		x.do("edit.newline")
		x.do("edit.insertLineAbove")
		x.do("cursor.lineUp")
		want := "\tfunc f() {\n\t\tx\n\n\n\t}\n"
		if got := x.text(); got != want {
			t.Errorf("newline then insertLineAbove then arrow away left orphan indent:\n got %q\nwant %q", got, want)
		}
	})
}
