package giosurface

import (
	"context"
	"strings"
	"testing"

	"gioui.org/io/key"
)

// Sixth review of R85a (be-close f49a9a23): the answering key's swallow
// driven through Gio's own router and the transcribed macOS window
// (ime_gio_test.go), the whole workspace as the client. Failing tests
// only.

// chord is a shortcut as Gio's macOS window sends it, the letter let go
// while Command is still down: its key-up carries Command, so the
// shortcut's filter takes it.
func (g *gotoRig) chord(name key.Name, mods key.Modifiers) {
	g.w.processEvent(key.Event{Name: name, Modifiers: mods, State: key.Press})
	g.frame()
	g.w.processEvent(key.Event{Name: name, Modifiers: mods, State: key.Release})
	g.frame()
}

// cmd-W from find's box closes the box and the tab (b.txt, clean). The W
// that closed the box is swallowed "until its key-up", which never comes:
// on macOS AppKit sends no keyUp at all for a Command chord (the guest's
// trace: 0 key-ups of W, the round-6 guest rig, M1), and where it does
// (X11, or a key-up Gio's macOS window sends for a key it saw go down)
// Command let go first makes it a bare W no filter of the surface takes.
// So the next w the person types into a.txt is dropped. MUST: keys after a
// box closes land where the person is. Here Command is let go first.
func TestZZRev6ChordKeyUpWithoutCommandEatsNextLetter(t *testing.T) {
	const a = "one\nsix\n" // no w
	g := newGoto2Rig(t, map[string]string{"a.txt": a, "b.txt": "bee\n"}, "a.txt")
	if err := g.l.W.Open(nopHost{}, "b.txt", nil); err != nil {
		t.Fatal(err)
	}
	g.until("b.txt is shown", func() bool { return g.l.W.Text() == "bee\n" && !g.l.W.Busy() })
	g.chord("F", key.ModShortcut)
	if g.l.W.CaretIn() != "find" {
		t.Fatalf("cmd-F: keys in %q", g.l.W.CaretIn())
	}
	g.w.processEvent(key.Event{Name: "W", Modifiers: key.ModShortcut, State: key.Press})
	g.frame()
	g.w.processEvent(key.Event{Name: "W", State: key.Release}) // Command let go first
	g.frame()
	g.until("a.txt is shown", func() bool { return g.l.W.Text() == a && !g.l.W.Busy() })
	g.key("w")
	if got := g.l.W.Text(); !strings.Contains(got, "w") {
		t.Fatalf("w typed into a.txt after cmd-W closed find's box and b.txt (Command let go before W): dropped, a.txt %q", got)
	}
}

// The same from one box to another: find's box, then cmd-P (quick open
// takes the slot), Command let go before P; the person types "p" to find
// a file whose name starts with p. The p is dropped: the box filters on
// what is left.
func TestZZRev6BoxToBoxChordEatsFirstLetter(t *testing.T) {
	g := newGoto2Rig(t, map[string]string{"a.txt": "one\ntwo\n", "parse.go": "package p\n", "zed.go": "package z\n"}, "a.txt")
	g.l.W.SetPaths(func(context.Context, bool) ([]string, error) { return []string{"a.txt", "parse.go", "zed.go"}, nil })
	g.chord("F", key.ModShortcut)
	if g.l.W.CaretIn() != "find" {
		t.Fatalf("cmd-F: keys in %q", g.l.W.CaretIn())
	}
	g.w.processEvent(key.Event{Name: "P", Modifiers: key.ModShortcut, State: key.Press})
	g.frame()
	g.w.processEvent(key.Event{Name: "P", State: key.Release}) // Command let go first
	g.frame()
	if g.l.W.CaretIn() != "open" {
		t.Fatalf("cmd-P from find: keys in %q", g.l.W.CaretIn())
	}
	g.key("p")
	g.key("a")
	g.until("quick open lists", func() bool { rows, _ := g.l.W.QuickRows(); return len(rows) > 0 })
	rows, _ := g.l.W.QuickRows()
	if g.l.W.SelectedText() != "" || len(rows) == 0 || !strings.Contains(rows[0], "parse.go") {
		t.Fatalf("typed \"pa\" into quick open after cmd-P from find (Command let go before P): the p was dropped, rows %q", rows)
	}
}
