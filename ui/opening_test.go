package ui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// quickOpenGated opens quick open on name, whose read waits at its gate,
// and presses enter: the read is under way.
func quickOpenGated(t *testing.T, name string) (*Workspace, *gateStore, *surface, chan struct{}) {
	t.Helper()
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "package b\n", "c.go": "package c\n"})
	w.SetPaths(func(context.Context, bool) ([]string, error) { return []string{"a.go", "b.go", "c.go"}, nil })
	s.settle()
	gate := g.gate(w.cfg.Root + "/" + name)
	s.quickOpen()
	s.typ(name)
	s.settle()
	s.press(port.KeyEnter, 0)
	g.waitEntered(t, w.cfg.Root+"/"+name)
	s.frame()
	return w, g, s, gate
}

// While b.go is read: text, an editing key, an undo, a paste are not put
// in a.go, the file left; one line says why. b.go then shows as it is, and
// typing reaches it.
func TestOpeningDropsTypingIntoTheFileLeft(t *testing.T) {
	w, _, s, gate := quickOpenGated(t, "b.go")
	s.typ("x")
	s.press(port.KeyBackspace, 0)
	s.chord('z', 0)
	w.Event(s.h, port.PasteEvent{Text: "P"})
	if tabText(w, "a.go") != "package a\n" || !strings.Contains(w.Message(), "b.go is still opening") {
		t.Fatalf("a.go %q, said %q", tabText(w, "a.go"), w.Message())
	}
	close(gate)
	s.landed()
	s.settle()
	s.typ("y")
	if tabText(w, "b.go") != "ypackage b\n" || tabText(w, "a.go") != "package a\n" {
		t.Fatalf("b.go %q a.go %q", tabText(w, "b.go"), tabText(w, "a.go"))
	}
}

// The open ends without b.go: a failed read, esc (with a selection in
// a.go: esc cancels the open all the same), a host open of c.go. The drop
// ends with it: typing reaches the file shown, never stranded.
func TestOpeningDropEndsWithTheOpen(t *testing.T) {
	for _, how := range []string{"failed", "esc with a selection", "host open"} {
		t.Run(how, func(t *testing.T) {
			w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "package b\n", "c.go": "package c\n"})
			w.SetPaths(func(context.Context, bool) ([]string, error) { return []string{"a.go", "b.go", "c.go"}, nil })
			s.settle()
			s.press(port.KeyRight, port.ModShift)
			gate := g.gate(w.cfg.Root + "/b.go")
			released := false
			defer func() {
				if !released {
					close(gate)
				}
			}()
			if how == "failed" {
				g.mu.Lock()
				g.fail[w.cfg.Root+"/b.go"] = errors.New("disk on fire")
				g.mu.Unlock()
			}
			s.quickOpen()
			s.typ("b.go")
			s.settle()
			s.press(port.KeyEnter, 0)
			g.waitEntered(t, w.cfg.Root+"/b.go")
			s.frame()
			want := "a.go"
			switch how {
			case "failed":
				gate <- struct{}{}
				s.until("the read fails", func() bool { return strings.Contains(w.Message(), "Failed to open") })
			case "esc with a selection":
				s.press(port.KeyEscape, 0)
				s.until("cancelled", func() bool { return !w.Loading() })
			case "host open":
				if err := w.Open(s.h, w.cfg.Root+"/c.go", nil); err != nil {
					t.Fatal(err)
				}
				s.until("c.go shown", func() bool { return w.cur.path == "c.go" })
				// R96: the person's open of b.go goes on and lands as a tab
				// only (c.go, asked later, is on screen); typing into c.go is
				// no longer dropped
				released = true
				close(gate)
				want = "c.go"
			}
			s.settle()
			s.press(port.KeyRight, 0)
			s.typ("y")
			if w.cur.path != want || !strings.Contains(tabText(w, want), "y") {
				t.Fatalf("after %s: shown %s, %s %q; said %q", how, w.cur.path, want, tabText(w, want), w.Message())
			}
		})
	}
}

// Another pane (the review) or a box (find over the file left) is not the
// file left: keys reach it as ever while b.go is read.
func TestOpeningOtherTargetsTakeKeys(t *testing.T) {
	w, _, s, gate := quickOpenGated(t, "b.go")
	defer close(gate)
	s.chord('f', 0)
	s.typ("pack")
	if w.inp == nil || w.inp.ed.Text() != "pack" {
		t.Fatalf("find's box while b.go is read: %v", w.inp != nil)
	}
}
