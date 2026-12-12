package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Reviewer: smart Enter continues what parseProsePrefix reads as a marker,
// without asking the block parser whether the line is a list item. A
// paragraph's continuation line that starts with a non-1 number and ". " is
// paragraph text in CommonMark (mdstyle says Para: an ordered marker other
// than 1 cannot interrupt a paragraph), yet Enter at its end types "2020. ".
func TestZZRevMdproseEnterNoMarkerOnParagraphText(t *testing.T) {
	src := "The year was\n2019. It rained"
	rig := newProse1bRig(t, src, 800, 400)
	rig.settle()
	rig.ed.SelectRange(rig.host, len(src), len(src))
	rig.pressKey(port.KeyEnter, 0)
	if got, want := rig.ed.Text(), src+"\n"; got != want {
		t.Fatalf("Enter at the end of a paragraph line = %q, want %q (the line is not a list item)", got, want)
	}
}

// Reviewer: Enter at the end of a fence opener inside a list item ("- ```go")
// continues the list: the new line is "- ", a new item, which ends the item
// holding the fence and so closes the code block the person just opened.
// The first body line of the fence must not get a list marker.
func TestZZRevMdproseEnterOnListFenceOpenerKeepsCode(t *testing.T) {
	src := "- ```go"
	rig := newProse1bRig(t, src, 800, 400)
	rig.settle()
	rig.ed.SelectRange(rig.host, len(src), len(src))
	rig.pressKey(port.KeyEnter, 0)
	got := rig.ed.Text()
	if strings.HasSuffix(got, "\n- ") {
		t.Fatalf("Enter on a list item's fence opener = %q: a new list item ends the code block (want the item's content indent, e.g. %q)", got, src+"\n  ")
	}
}

// Reviewer: autoMarkProse marks a caret's line as an auto-inserted prose
// prefix when its text equals ANY caret's prefix (the fallback loop), so
// with two carets the outdented "- " that Enter left on an empty nested
// item (a line the person wrote; a single caret never marks it) is taken
// for the editor's own and removed when the caret leaves the line.
func TestZZRevMdproseEnterMultiCaretOutdentNotStripped(t *testing.T) {
	// Control: one caret on the empty nested item. Enter outdents it to
	// "- " and leaving the line keeps it.
	src := "- a\n\n  - \n"
	one := newProse1bRig(t, src, 800, 400)
	one.settle()
	one.ed.SelectRange(one.host, 9, 9) // end of "  - "
	one.pressKey(port.KeyEnter, 0)
	if got, want := one.ed.Text(), "- a\n\n- \n"; got != want {
		t.Fatalf("setup: Enter on empty nested item = %q, want %q", got, want)
	}
	one.pressKey(port.KeyUp, 0)
	if got, want := one.ed.Text(), "- a\n\n- \n"; got != want {
		t.Fatalf("setup: single caret leaving the outdented item = %q, want %q", got, want)
	}

	// Two carets: the end of "- a" (continues the list) and the same empty
	// nested item. The outdented "- " must behave as with one caret.
	two := newProse1bRig(t, src, 800, 400)
	two.settle()
	two.ed.setSel(0, selection.Caret(3), selection.Caret(9))
	two.pressKey(port.KeyEnter, 0)
	if got, want := two.ed.Text(), "- a\n- \n\n- \n"; got != want {
		t.Fatalf("setup: Enter with two carets = %q, want %q", got, want)
	}
	two.pressKey(port.KeyUp, 0) // both carets leave their lines untouched
	// The first caret's "- " is Enter's own and goes (R87); the second's is
	// what the person's "  - " became and stays, as with one caret.
	if got, want := two.ed.Text(), "- a\n\n\n- \n"; got != want {
		t.Fatalf("leaving both lines = %q, want %q (the outdented item was stripped as if Enter had typed it)", got, want)
	}
}
