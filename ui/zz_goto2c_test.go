package ui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer (be-goto2 round 3, d3a7d3db): the type-ahead holder
// (typeahead.go). Each test starts from quickOpenGated: quick open's enter
// on b.go, whose read waits at its gate, so keys are being held for b.go.

// A host open (dt open, an agent's open) of c.go while keys are held for
// b.go: c.go is shown and supersedes b.go's open, whose callback then never
// runs. The holder must not outlive it: keys typed into c.go afterwards
// must reach c.go (or be dropped with a line), never be swallowed.
func TestZZGoto2cHostOpenWhileHeldSwallowsKeys(t *testing.T) {
	w, _, s, gate := quickOpenGated(t, "b.go")
	s.typ("x")
	if err := w.Open(s.h, w.cfg.Root+"/c.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("c.go shown", func() bool { return w.cur != nil && w.cur.path == "c.go" })
	close(gate)
	s.landed()
	s.settle()
	cur := w.cur.path
	s.typ("y")
	s.press(port.KeyEnter, 0)
	s.settle()
	if got := tabText(w, cur); !strings.HasPrefix(got, "y\n") {
		t.Fatalf("after a host open of c.go while keys were held for b.go, %s is shown and typing \"y\" + enter "+
			"left it %q (held for a file whose open was superseded: never played, never dropped); said %q",
			cur, got, w.Message()) // manager, round 4: ahead (the holder) is gone
	}
}

// A held key that opens another file during the replay (cmd-P, the name,
// enter): what was typed after that enter belongs to the second file. A
// held key would be held again for it; held text is played straight into
// the editor with the keys, which is still b.go, the file just left.
func TestZZGoto2cReplayedOpenThenTextLandsInFileLeft(t *testing.T) {
	w, _, s, gate := quickOpenGated(t, "b.go")
	s.chord('p', 0) // cmd-P, held
	s.typ("c.go")
	s.press(port.KeyEnter, 0)
	s.typ("x") // for c.go
	said := w.Message()
	close(gate)
	s.landed()
	s.settle()
	if strings.Contains(tabText(w, "b.go"), "x") || strings.Contains(tabText(w, "a.go"), "x") {
		t.Fatalf("typed after the held cmd-P c.go enter, \"x\" landed in the file left: b.go %q a.go %q c.go %q (cur %s), said %q",
			tabText(w, "b.go"), tabText(w, "a.go"), tabText(w, "c.go"), w.cur.path, w.Message())
	}
	if !strings.HasPrefix(tabText(w, "c.go"), "x") && !strings.Contains(said+" "+w.Message(), "not typed") {
		t.Fatalf("\"x\" neither in c.go %q nor said dropped: %q / %q", tabText(w, "c.go"), said, w.Message())
	}
}

// Same, with the second open itself slow and the typed text after it a
// key event mixed with text: order across the two holders.
func TestZZGoto2cReplayedOpenOrderAcrossHolders(t *testing.T) {
	w, g, s, gate := quickOpenGated(t, "b.go")
	gateC := g.gate(w.cfg.Root + "/c.go")
	s.chord('p', 0)
	s.typ("c.go")
	s.press(port.KeyEnter, 0)
	s.typ("1")
	s.press(port.KeyRight, 0)
	s.typ("2")
	close(gate)
	s.until("b.go shown", func() bool { return w.cur != nil && w.cur.path == "b.go" })
	close(gateC)
	s.landed()
	s.settle()
	if tabText(w, "b.go") != "package b\n" || tabText(w, "a.go") != "package a\n" {
		t.Fatalf("keys for c.go landed in a file left: a.go %q b.go %q c.go %q", tabText(w, "a.go"), tabText(w, "b.go"), tabText(w, "c.go"))
	}
	if got := tabText(w, "c.go"); got != "1p2ackage c\n" && !strings.Contains(w.Message(), "not typed") {
		t.Fatalf("c.go %q, want \"1p2ackage c\\n\" (1, right, 2 in order); said %q", got, w.Message())
	}
}

// cmd-V in a.go, then a person's open of b.go (a crumb's file) before the
// clipboard answers. The paste was owed to a.go's editor (keysHost); the
// keys moved to b.go at once, so the answer must be dropped with a line
// (or land in a.go), never be held and played into b.go, nor vanish
// without a line.
func TestZZGoto2cPasteAskedInFileLeftPlayedIntoOpened(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "package b\n"})
	s.settle()
	gate := g.gate(w.cfg.Root + "/b.go")
	s.chord('v', 0)
	if s.h.paste == 0 {
		t.Fatal("cmd-V asked no paste")
	}
	w.openFile(s.h, w.cfg.Root+"/b.go", "b.go", true) // a crumb's open, say
	g.waitEntered(t, w.cfg.Root+"/b.go")
	w.Event(s.h, port.PasteEvent{Text: "P"})
	said := w.Message()
	s.frame()
	close(gate)
	s.landed()
	s.settle()
	inA, inB := strings.Contains(tabText(w, "a.go"), "P"), strings.Contains(tabText(w, "b.go"), "P")
	if inB {
		t.Fatalf("a paste asked in a.go landed in b.go (opened after the ask): b.go %q; said %q", tabText(w, "b.go"), said)
	}
	if !inA && !strings.Contains(said+" "+w.Message(), "not pasted") {
		t.Fatalf("a paste asked in a.go vanished without a line: a.go %q b.go %q; said %q / %q", tabText(w, "a.go"), tabText(w, "b.go"), said, w.Message())
	}
}

// esc while keys are held, but a.go has a selection, so esc goes to a.go's
// editor (escTaken) and the open is not cancelled: the held keys are
// dropped, then what is typed next lands in a.go, the file left, and b.go
// still opens over it. "esc cancels the open" is false here.
func TestZZGoto2cEscWithSelectionKeepsOpenKeysToFileLeft(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "package b\n", "c.go": "package c\n"})
	w.SetPaths(func(context.Context, bool) ([]string, error) { return []string{"a.go", "b.go", "c.go"}, nil })
	s.settle()
	gate := g.gate(w.cfg.Root + "/b.go")
	s.press(port.KeyRight, port.ModShift) // a selection in a.go
	s.press(port.KeyRight, port.ModShift)
	s.quickOpen()
	s.typ("b.go")
	s.settle()
	s.press(port.KeyEnter, 0)
	g.waitEntered(t, w.cfg.Root+"/b.go")
	s.frame()
	s.typ("q")
	s.press(port.KeyEscape, 0)
	s.frame()
	s.typ("x")
	s.frame()
	close(gate)
	s.landed()
	s.settle()
	if w.cur.path == "b.go" && strings.Contains(tabText(w, "a.go"), "x") {
		t.Fatalf("esc (a.go had a selection) did not cancel b.go's open, but the keys went back to a.go: "+
			"\"x\" landed in a.go %q, then b.go was shown over it; said %q", tabText(w, "a.go"), w.Message())
	}
}

// A read that never ends (a hung disk): everything typed is held, with no
// bound; the person sees "opening… (esc cancels)" and nothing they type
// shows. Typing on for a while must not grow the holder without bound.
// Retired by the manager (round 4: no holder): typing on while the read
// hangs puts nothing in a.go and says one line.
func TestZZGoto2cHeldForeverIsBounded(t *testing.T) {
	w, _, s, gate := quickOpenGated(t, "b.go")
	defer close(gate)
	for i := 0; i < 20000; i++ {
		s.typ("x")
		if i%500 == 0 {
			s.frame()
		}
	}
	if tabText(w, "a.go") != "package a\n" || !strings.Contains(w.Message(), "still opening") {
		t.Fatalf("a read that never ends: a.go %q, said %q", tabText(w, "a.go"), w.Message())
	}
}

// Held cmd-F, "foo", enter for a slow b.go: the same as typed into b.go
// already shown (the match selected). Held text is played straight into
// the box's editor (no findSync), so enter may step with the query before
// it. (esc is not held: it cancels the open, by design.)
// Under R96 (no yank): cmd-F, "foo", enter while b.go is read opens Find
// over a.go; when b.go lands it goes to a background tab without yanking
// the active Find box, and neither file is edited.
func TestZZGoto2cHeldFindPlaysAsTyped(t *testing.T) {
	const b = "package b\nfoo one\nfoo two\nfoo three\n"
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": b})
	w.SetPaths(func(context.Context, bool) ([]string, error) { return []string{"a.go", "b.go"}, nil })
	s.settle()
	gate := g.gate(w.cfg.Root + "/b.go")
	s.quickOpen()
	s.typ("b.go")
	s.settle()
	s.press(port.KeyEnter, 0)
	g.waitEntered(t, w.cfg.Root+"/b.go")
	s.frame()
	s.chord('f', 0)
	s.typ("foo")
	s.press(port.KeyEnter, 0)
	close(gate)
	s.landed()
	s.settle()
	// R96: b.go must not yank the active Find box; it lands as a background tab.
	if w.cur.path != "a.go" || tabText(w, "a.go") != "package a\n" || tabText(w, "b.go") != b || w.tabs["b.go"] == nil || w.inp == nil || w.inp.kind != inputFind {
		t.Fatalf("shown %s, a.go %q, b.go %q, hasB %v, inp %v", w.cur.path, tabText(w, "a.go"), tabText(w, "b.go"), w.tabs["b.go"] != nil, w.inp)
	}
	_ = fmt.Sprint()
}

// Held "go to the review" key then text: the review's excerpt or a line,
// never silently nowhere (the router would say "no excerpt has the caret").
func TestZZGoto2cHeldTextAfterPaneSwitchSaysWhereItWent(t *testing.T) {
	w, _, s, gate := quickOpenGated(t, "b.go")
	s.chord('R', port.ModAlt) // cmd-2: the review pane
	s.typ("x")
	close(gate)
	s.landed()
	s.settle()
	all := tabText(w, "a.go") + tabText(w, "b.go") + tabText(w, "c.go")
	if !strings.Contains(all, "x") && w.Message() == "" {
		t.Fatalf("held cmd-2 then x: x went nowhere and nothing was said (focus %q)", w.Focus())
	}
}
