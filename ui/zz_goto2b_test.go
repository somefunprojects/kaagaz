package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer (be-goto2, re-review of 63ac6698): quick open's "still opening"
// drop lasts one frame; the read can last longer.

func gatedQuick(t *testing.T) (*Workspace, *gateStore, *surface) {
	t.Helper()
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "package b\n"})
	w.SetPaths(func(context.Context, bool) ([]string, error) { return []string{"a.go", "b.go"}, nil })
	s.settle()
	return w, g, s
}

func tabText(w *Workspace, name string) string {
	if t := w.tabs[name]; t != nil && t.ed != nil {
		return t.ed.Text()
	}
	return ""
}

// Quick open, enter on b.go whose read takes longer than a frame (a big
// file, a slow disk), then a letter typed a frame later: the person left
// a.go; the letter must not be typed into a.go.
func TestZZGoto2bQuickOpenSlowReadTypeLandsInFileLeft(t *testing.T) {
	w, g, s := gatedQuick(t)
	gate := g.gate(w.cfg.Root + "/b.go")
	s.quickOpen()
	s.typ("b.go")
	s.settle()
	if !strings.Contains(selRow(w), "b.go") {
		t.Fatalf("selected row %q", selRow(w))
	}
	s.press(port.KeyEnter, 0)
	g.waitEntered(t, w.cfg.Root+"/b.go")
	s.frame() // one frame: the read is still under way
	s.typ("x")
	close(gate)
	s.landed()
	s.settle()
	if strings.Contains(tabText(w, "a.go"), "x") {
		t.Fatalf("typed after quick open's enter on b.go, landed in a.go (left): %q; shown %q; said %q", tabText(w, "a.go"), w.Summary().File, w.Message())
	}
}

// The same with a paste: cmd-V a frame after the enter, answered the
// frame after.
func TestZZGoto2bQuickOpenSlowReadPasteLandsInFileLeft(t *testing.T) {
	w, g, s := gatedQuick(t)
	gate := g.gate(w.cfg.Root + "/b.go")
	s.quickOpen()
	s.typ("b.go")
	s.settle()
	s.press(port.KeyEnter, 0)
	g.waitEntered(t, w.cfg.Root+"/b.go")
	s.frame()
	s.chord('v', 0)
	s.frame()
	s.w.Event(s.h, port.PasteEvent{Text: "PASTED"})
	close(gate)
	s.landed()
	s.settle()
	if strings.Contains(tabText(w, "a.go"), "PASTED") {
		t.Fatalf("pasted after quick open's enter on b.go, landed in a.go (left): %q; shown %q", tabText(w, "a.go"), w.Summary().File)
	}
}

// A fast typist: enter on b.go (read at once, not gated) and the next
// letter in the same batch of input. Every mainstream editor types it in
// the file opened; it must not be lost.
// Retired by the manager (round 4: dropped, not replayed): the letter
// typed before b.go is shown is not put in a.go; it is dropped with one
// line, or (b.go shown at once) typed into b.go.
func TestZZGoto2bQuickOpenEnterThenLetterSameBatchNotLost(t *testing.T) {
	w, s := newQuick(t, map[string]string{"a.go": "package a\n", "b.go": "package b\n"})
	s.quickOpen()
	s.typ("b.go")
	s.settle()
	s.press(port.KeyEnter, 0)
	s.typ("x")
	said := w.Message()
	s.settle()
	if strings.Contains(tabText(w, "a.go"), "x") {
		t.Fatalf("x landed in a.go, the file left: %q", tabText(w, "a.go"))
	}
	if !strings.Contains(tabText(w, "b.go"), "x") && !strings.Contains(said, "not typed") {
		t.Fatalf("x typed right after enter went nowhere without a line (b.go %q): said %q", tabText(w, "b.go"), said)
	}
}

// The paste-owner rule (keysHost): a paste asked by the box and never
// answered, the box closed, then a paste asked by the code and answered:
// the code gets it, once.
func TestZZGoto2bNeverAnsweredBoxPasteThenCodePaste(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": "package a\n"})
	w.Event(s.h, port.KeyEvent{Key: port.KeyRune, Rune: 'G', Mods: port.ModCtrl})
	s.frame()
	if w.CaretIn() != "goto" {
		t.Fatalf("ctrl-G: keys in %q", w.CaretIn())
	}
	s.chord('v', 0) // never answered
	s.frame()
	s.press(port.KeyEscape, 0)
	s.frame()
	s.chord('v', 0)
	s.frame()
	w.Event(s.h, port.PasteEvent{Text: "PP"})
	s.frame()
	if got := tabText(w, "a.go"); strings.Count(got, "PP") != 1 {
		t.Fatalf("code paste after a never-answered box paste: %q, said %q", got, w.Message())
	}
}

// The comment box: cmd-V in it, answered: the text is in the comment box.
// Then cmd-V in the code and the comment box opens in the same drain: the
// code's paste never lands in the comment.
func TestZZGoto2bCommentBoxPaste(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": "package a\n"})
	s.chord('k', 0)
	s.frame()
	if w.CaretIn() != "comment" {
		t.Skipf("cmd-K: keys in %q", w.CaretIn())
	}
	s.chord('v', 0)
	s.frame()
	w.Event(s.h, port.PasteEvent{Text: "PP"})
	s.frame()
	if w.comp == nil || !strings.Contains(w.comp.ed.Text(), "PP") {
		t.Fatalf("paste in the comment box: comp %v, said %q", w.comp != nil, w.Message())
	}
	s.press(port.KeyEscape, 0)
	s.settle()
	if w.CaretIn() != "file" {
		t.Skipf("esc: keys in %q", w.CaretIn())
	}
	s.chord('v', 0)
	s.chord('k', 0)
	s.frame()
	w.Event(s.h, port.PasteEvent{Text: "QQ"})
	s.frame()
	if w.comp != nil && strings.Contains(w.comp.ed.Text(), "QQ") {
		t.Fatalf("the code's paste landed in the comment box opened after it: %q", w.comp.ed.Text())
	}
	if !strings.Contains(tabText(w, "a.go"), "QQ") && !strings.Contains(w.Message(), "Paste cancelled") {
		t.Fatalf("the code's paste vanished without a line: code %q, said %q", tabText(w, "a.go"), w.Message())
	}
}

// Surfaces that answer every request (textsurface, Offscreen: the
// scenario runner and dt's loop): a box's paste, esc, the code's paste,
// then both answers. The code gets one paste, not two.
func TestZZGoto2bTwoAnswersNotPastedTwice(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": "package a\n"})
	s.chord('f', 0)
	s.frame()
	s.chord('v', 0)
	s.press(port.KeyEscape, 0)
	s.chord('v', 0)
	s.frame()
	w.Event(s.h, port.PasteEvent{Text: "PP"})
	w.Event(s.h, port.PasteEvent{Text: "PP"})
	s.frame()
	if got := tabText(w, "a.go"); strings.Count(got, "PP") > 1 {
		t.Fatalf("one paste asked by the code, pasted %d times: %q", strings.Count(got, "PP"), got)
	}
}
