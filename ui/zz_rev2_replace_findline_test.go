package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// SMALL. Replace all is cmd-alt-enter (VS Code's): in VS Code it works with
// the keys in either line of the box. Here, with the keys back in the find
// line (tab, or cmd-F), cmd-alt-enter replaces nothing and closes the count.
func TestZZRev2ReplaceAllFromFindLine(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	s.openRepl("beta", "B")
	s.press(port.KeyTab, 0)
	if w.inp == nil || w.inp.onRepl {
		t.Fatal("setup: tab did not give the find line the keys")
	}
	s.replAll()
	if w.Text() != "alpha B\ngamma B\nB delta\n" {
		t.Fatalf("cmd-alt-enter in the find line: text %q, count %q", w.Text(), w.FindCount())
	}
}
