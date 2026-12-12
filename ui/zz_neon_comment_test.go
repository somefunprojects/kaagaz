package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

func clickAt(w *Workspace, h port.Host, p port.Point) {
	w.Event(h, port.PointerEvent{Kind: port.PointerMove, Pos: p})
	w.Event(h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Clicks: 1, Pos: p})
	w.Event(h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Clicks: 1, Pos: p})
}

func neonLines(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %03d of the file\n", i)
	}
	return b.String()
}

// Finding 1a: commentButton passes selected=false to codeMoved, so clicking
// the gutter '+' button on a host-placed selection whose right end was never
// painted opens the comment box on unseen text (while cmd-K refuses).
func TestZZNeonCommentButtonUnseenHostSelection(t *testing.T) {
	longLine := "var longIdent = \"" + strings.Repeat("x", 300) + "\"\nsecond line\n"
	w, _, s := gatedWorkspace(t, map[string]string{"a.go": longLine})
	s.size = port.Point{X: 700, Y: 400}
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()

	if err := w.Open(s.h, "a.go", &wire.LineRange{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	s.frame()

	// Confirm cmd-K refuses because the host selection extends past the right edge.
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'K', Mods: port.ModCmd})
	if w.Composing() {
		t.Fatalf("precondition failed: cmd-K should refuse unseen host selection")
	}
	s.frame()

	// Now click the selection's '+' button in the gutter.
	_, at, sel, ok := w.CommentButton()
	if !ok || !sel {
		t.Fatalf("expected selection comment button to be painted, got ok=%v sel=%v", ok, sel)
	}
	clickAt(w, s.h, at)
	if w.Composing() {
		t.Fatalf("gutter '+' button opened the comment box on an unseen host selection (msg=%q)", w.Message())
	}
}

// Finding 1b: clicking the selection's '+' button on a host selection taller
// than the screen says "press again" (a loop) instead of refusing because the
// selection is bigger than the screen.
func TestZZNeonCommentButtonTooTallHostSelectionLoops(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{"a.go": neonLines(100)})
	s.size = port.Point{X: 700, Y: 300}
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()

	if err := w.Open(s.h, "a.go", &wire.LineRange{From: 1, To: 80}); err != nil {
		t.Fatal(err)
	}
	s.frame()

	_, at, sel, ok := w.CommentButton()
	if !ok || !sel {
		t.Fatalf("expected selection comment button to be painted, got ok=%v sel=%v", ok, sel)
	}
	clickAt(w, s.h, at)
	if w.Composing() {
		t.Fatalf("gutter '+' button opened the comment box on a host selection taller than the screen")
	}
	if strings.Contains(w.Message(), "press again") {
		t.Fatalf("gutter '+' button told user to %q on a host selection that can never fit on screen", w.Message())
	}
}

// Finding 2: cmd-\ (splitTab -> secondView) copies the first view's selection
// with SelectRange, dropping hostSel. An unseen host selection taller than the
// screen then passes cmd-K in the second view.
func TestZZNeonSplitTabDropsHostSel(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{"a.go": neonLines(100)})
	s.size = port.Point{X: 1200, Y: 300}
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()

	if err := w.Open(s.h, "a.go", &wire.LineRange{From: 1, To: 80}); err != nil {
		t.Fatal(err)
	}
	s.frame()

	// Confirm cmd-K refuses in the first view.
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'K', Mods: port.ModCmd})
	if w.Composing() {
		t.Fatalf("precondition failed: cmd-K should refuse too-tall host selection")
	}

	// Split the file into a second side (cmd-\).
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: '\\', Mods: port.ModCmd})
	s.frame()

	// Press cmd-K in the second view: lines 16..80 were never painted in either view.
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'K', Mods: port.ModCmd})
	if w.Composing() {
		first, last, _ := w.ComposerLines()
		t.Fatalf("cmd-K in split second view opened comment box on unseen host selection lines %d-%d", first, last)
	}
}
