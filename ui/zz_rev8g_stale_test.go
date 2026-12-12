package ui

// rev8-fl12-g (eighth fresh reviewer of job G, R84): each frame drops the
// aim of the tabs and of the list the review pane shows (forgetPainted),
// not of a list it does not show: the code view's while a multibuffer is
// over it. When the host closes the multibuffer, the code view's aim is
// the one of the last frame that painted it, long ago, and the comment
// key pressed before the next frame acts on it: a box on a file and line
// the screen does not show.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestZZRev8gKeyAfterHostClosesTheMultibuffer(t *testing.T) {
	l, s, _, root := g84Loop(t, "")
	if err := l.W.CodeGoTo(s.h, "target new"); err != nil {
		t.Fatal(err)
	}
	s.settle() // the code view painted, caret on f.txt line 3
	if err := os.WriteFile(filepath.Join(root, "g.txt"), []byte("gee 1\ngee 2\ngee 3\ngee 4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := l.W.OpenMultibuffer(s.h, []string{"g.txt:1-4"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	s.settle() // many frames of g.txt: the code view is not painted in any of them
	if l.W.Multibuffer() == nil {
		t.Fatalf("no multibuffer: %q", l.W.Message())
	}
	if err := l.W.MultibufferGoTo(s.h, "gee 2"); err != nil { // the person's caret in it
		t.Fatal(err)
	}
	s.settle()
	// the host closes it; the person's cmd-K comes before the next frame,
	// on the screen that shows g.txt
	l.W.CloseMultibuffer(s.h)
	s.driver().Chord('K', 0)
	if c := l.W.comp; c != nil {
		t.Errorf("BIG: cmd-K with g.txt on the screen opened a box on %s %q, a view no frame painted since the multibuffer opened (%q)",
			c.tab.path, c.sel.Quote, l.W.Message())
	} else if !strings.Contains(l.W.Message(), "press again") {
		t.Logf("refused: %q", l.W.Message())
	}
}
