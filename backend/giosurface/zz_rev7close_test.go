package giosurface

import (
	"strings"
	"testing"

	"gioui.org/io/key"

	"github.com/somefunprojects/kaagaz/ui"
)

// Seventh review of R85a (be-close 579d4c39): the keys-down state (ui
// find.go, "keys down") fed by the surface's catch-all key filter, driven
// through Gio's router and the transcribed macOS window (ime_gio_test.go),
// the whole workspace as the client. Failing tests only.

// tap is a key typed as Gio's macOS window sends it (gio_onKeys):
// interpretKeyEvents first (insertText: the text), then the key's press
// named by charactersIgnoringModifiers upper-cased; a frame; its keyUp
// with the modifiers held then; a frame.
func (g *gotoRig) tap(text string, name key.Name, upMods key.Modifiers) {
	if text != "" {
		g.w.insertText(text, noRange)
	}
	g.w.processEvent(key.Event{Name: name, State: key.Press})
	g.frame()
	g.w.processEvent(key.Event{Name: name, Modifiers: upMods, State: key.Release})
	g.frame()
}

// s answers b.txt's prompt and is held (press-and-hold off, or X11): the
// save lands, b.txt closes, a.txt (caret on line 2, column 1) is shown,
// and s's repeats are ignored as they should be (heldText) — but each
// dropped repeat's text still has Gio's report of the caret after it (a
// SelectionEvent one further on, behind the EditEvent), and that is
// applied to a.txt: its caret walks right one column per repeat. The x
// the person types after letting s go lands three columns on, at the end
// of "six". Promise: a held key's repeats never reach what was under the
// box. Round 6's swallow did the same (a1b00202); a long hold walks the
// caret as far as the repeats go.
func TestZZRev7HeldRepeatsWalkTheCaret(t *testing.T) {
	const a = "one\nsix\n" // no s, no x
	g := newGoto2Rig(t, map[string]string{"a.txt": a, "b.txt": "bee\n"}, "a.txt")
	g.w.processEvent(key.Event{Name: key.NameDownArrow, State: key.Press})
	g.frame()
	g.w.processEvent(key.Event{Name: key.NameDownArrow, State: key.Release})
	g.frame()
	if err := g.l.W.Open(nopHost{}, "b.txt", nil); err != nil {
		t.Fatal(err)
	}
	g.until("b.txt is shown", func() bool { return g.l.W.Text() == "bee\n" && !g.l.W.Busy() })
	g.tap("w", "W", 0)
	g.chord("W", key.ModShortcut)
	// R85b (converted by the builder): cmd-S pressed and held (a chord types nothing)
	g.w.processEvent(key.Event{Name: "S", Modifiers: key.ModShortcut, State: key.Press})
	g.frame()
	g.until("b.txt saved and closed, a.txt shown", func() bool { return g.l.W.Text() == a && !g.l.W.Busy() })
	if g.disk("b.txt") != "wbee\n" || g.pos() != "Ln 2, Col 1" {
		t.Fatalf("after s: b.txt %q, a.txt's caret at %s", g.disk("b.txt"), g.pos())
	}
	for range 3 { // its repeats
		g.w.processEvent(key.Event{Name: "S", Modifiers: key.ModShortcut, State: key.Press})
		g.frame()
	}
	at := g.pos()
	g.w.processEvent(key.Event{Name: "S", Modifiers: key.ModShortcut, State: key.Release})
	g.frame()
	g.tap("x", "X", 0)
	if got := g.l.W.Text(); got != "one\nxsix\n" {
		t.Fatalf("s held after it answered b.txt's prompt, three repeats ignored, then x typed: a.txt %q (its caret walked from Ln 2, Col 1 to %s)", got, at)
	}
}

// Space has no port key (Gio names it "Space"; mapKey: none): its press
// is no LetterPress and its key-up is never told, but its typed " " makes
// it the key down (heldText), for good. A box the host opens (its menu,
// its palette: Workspace.Run, no chord) opens "while it is down" and
// ignores it: the person's first space typed into find is dropped.
func TestZZRev7SpaceNeverLetGoHostOpensFind(t *testing.T) {
	g := newGoto2Rig(t, map[string]string{"a.txt": "ab b\n"}, "a.txt") // " b" once, "b" twice
	g.tap(" ", key.NameSpace, 0)
	g.l.W.Run(nopHost{}, ui.CmdFind) // the host's Find
	g.frame()
	if g.l.W.CaretIn() != "find" {
		t.Fatalf("the host's find: keys in %q", g.l.W.CaretIn())
	}
	g.tap(" ", key.NameSpace, 0)
	g.tap("b", "B", 0)
	if got := g.l.W.FindCount(); !strings.Contains(got, "of 1") {
		t.Fatalf("typed \" b\" into find (opened by the host after a space typed in a.txt): the space was dropped, find says %q (\" b\" matches once, \"b\" twice)", got)
	}
}
