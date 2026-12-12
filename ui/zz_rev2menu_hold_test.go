package ui

// Round 2 review of the right-click menu (rev2-nav-menu): the closing rule.
// AppKit sends no key-up for a Cmd chord (backend/giosurface/README.md,
// HostKey: "for a Cmd chord one is made up, because AppKit sends none"), so
// on macOS the chord that closed the menu is never let go as far as the
// workspace knows. These tests send no KeyRelease for it, as macOS does.

import (
	"strings"
	"testing"
)

// The promise: the closing key's repeats are taken "until its key-up,
// another key, a press or a focus change". Typed letters are other keys,
// but they reach the workspace as text (ReplaceText), never as strokes, so
// they do not end the hold: cmd-V closes the menu, the person types "foo",
// then cmd-V to paste, and nothing is pasted, silently.
func TestRev2MenuHoldOutlivesTyping(t *testing.T) {
	r := newDefRig(t)
	r.rpress(r.point("Helper"))
	r.frame()
	r.key("cmd-V") // closes the menu; macOS: no key-up ever comes
	r.frame()
	for _, c := range "foo" {
		r.typeText(string(c))
	}
	r.frame()
	r.key("cmd-V") // a new paste, after typing
	r.frame()
	if r.h.paste != 1 {
		t.Fatalf("cmd-V after typing pasted %d times, want 1: the closing chord's hold outlived typed keys", r.h.paste)
	}
}

// Doubt 2 as a person hits it: the menu is open and they type "apple". The
// first a closes the menu (taken, as promised); the word's own next letters
// must then land. Here the person dismissed with a, then typed "apple":
// the a of apple is taken as a "repeat" and "pple" lands. On macOS a held
// letter does not repeat by default (press and hold shows accents), so the
// rule guards a case that rarely happens and costs a letter that does.
func TestRev2MenuSameLetterAgainIsLost(t *testing.T) {
	r := newDefRig(t)
	at := r.caretAt()
	r.rpress(r.point("Helper"))
	r.frame()
	r.typeText("a") // closes the menu
	r.frame()
	for _, c := range "apple" {
		r.typeText(string(c))
	}
	r.frame()
	if !strings.Contains(r.text(), "apple") {
		got := r.text()
		i := strings.Index(got, "pple")
		t.Fatalf("typed \"apple\" after closing with a, the file has %q (was caret %d): a letter dropped silently", got[max(0, i-3):i+4], at)
	}

}

// A menu opened inside a selection keeps it (rule 2). A letter closes the
// menu (taken); the person then types a word over the selection. Each
// letter replaces the selection, a range a < b, which menuText takes as
// "rewriting what was never typed" (the input method's run): every letter
// is taken, silently, for as long as the selection stands. Not one gesture
// but the whole word, and any number after it.
func TestRev2MenuTypingOverASelectionIsAllLost(t *testing.T) {
	r := newDefRig(t)
	at := strings.Index(r.text(), "Helper")
	r.w.cur.ed.SelectRange(r.h, at, at+6)
	r.frame()
	r.rpress(r.point("Helper"))
	r.frame()
	if r.menu() == nil || r.selected() != "Helper" {
		t.Fatalf("menu %v, selected %q", r.menu(), r.selected())
	}
	r.typeText("x") // closes the menu
	r.frame()
	for _, c := range "Assist" {
		r.typeText(string(c))
	}
	r.frame()
	if !strings.Contains(r.text(), "ssist") {
		t.Fatalf("typed \"Assist\" over the selection after closing the menu: nothing landed (selected %q)", r.selected())
	}
}
