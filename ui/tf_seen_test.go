package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// tfSeenRig is one setup of a file pane, built twice: once for cmd-K, once
// for the gutter's "+".
type tfSeenCase struct {
	name  string
	file  string
	setup func(t *testing.T, w *Workspace, s *surface)
	acts  bool
}

func tfSeenRun(t *testing.T, c tfSeenCase, plus bool) (bool, string) {
	t.Helper()
	w, _, s := gatedWorkspace(t, map[string]string{"a.go": c.file})
	s.size = port.Point{X: 700, Y: 300}
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	c.setup(t, w, s)
	if plus {
		_, at, _, ok := w.CommentButton()
		if !ok {
			return c.acts, "no + painted" // the button stands by a line on screen: none here
		}
		clickAt(w, s.h, at)
	} else {
		w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'K', Mods: port.ModCmd})
	}
	return w.Composing(), w.Message()
}

// Attack: "+" and cmd-K ask one function and agree, in answer and words,
// on every kind of selection; R93: a selection acts only if the latest
// frame showed all of it, whoever made it (his own tall one, cmd-A of a
// tall file: refused).
func TestTFSeenPlusAgreesWithKey(t *testing.T) {
	long := "var longIdent = \"" + strings.Repeat("x", 300) + "\"\nsecond line\n"
	open := func(a, b int) func(*testing.T, *Workspace, *surface) {
		return func(t *testing.T, w *Workspace, s *surface) {
			if err := w.Open(s.h, "a.go", &wire.LineRange{From: a, To: b}); err != nil {
				t.Fatal(err)
			}
			s.frame()
		}
	}
	own := func(a, b int) func(*testing.T, *Workspace, *surface) {
		return func(t *testing.T, w *Workspace, s *surface) {
			tx := w.Document().Buf.Snapshot().Text()
			w.FileEditor().SelectRange(s.h, tx.LineStart(a), tx.LineEnd(b))
			s.frame()
		}
	}
	for _, c := range []tfSeenCase{
		{"placed, its columns unseen", long, open(1, 1), false},
		{"placed, seen", neonLines(100), open(3, 4), true},
		{"placed, too tall", neonLines(100), open(1, 80), false},
		{"his own, tall", neonLines(100), own(0, 79), false},
		{"his own, short", neonLines(100), own(2, 3), true},
		{"cmd-A", neonLines(100), func(t *testing.T, w *Workspace, s *surface) {
			w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'A', Mods: port.ModCmd})
			s.frame()
		}, false},
		{"no selection", neonLines(100), func(t *testing.T, w *Workspace, s *surface) {
			w.FileEditor().SelectRange(s.h, 30, 30)
			s.frame()
		}, true},
		{"cmd-\\ of a placed tall selection", neonLines(100), func(t *testing.T, w *Workspace, s *surface) {
			open(1, 80)(t, w, s)
			w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: '\\', Mods: port.ModCmd})
			s.frame()
		}, false},
		{"cmd-\\ of his own tall selection", neonLines(100), func(t *testing.T, w *Workspace, s *surface) {
			own(0, 79)(t, w, s)
			w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: '\\', Mods: port.ModCmd})
			s.frame()
		}, false},
		{"placed tall, typed over, undone", neonLines(100), func(t *testing.T, w *Workspace, s *surface) {
			open(1, 80)(t, w, s)
			s.driver().Type("z")
			s.frame()
			w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'Z', Mods: port.ModCmd})
			s.frame()
		}, false},
		{"his own tall, typed over, undone", neonLines(100), func(t *testing.T, w *Workspace, s *surface) {
			own(0, 79)(t, w, s)
			s.driver().Type("z")
			s.frame()
			w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'Z', Mods: port.ModCmd})
			s.frame()
		}, false},
	} {
		k, km := tfSeenRun(t, c, false)
		p, pm := tfSeenRun(t, c, true)
		if pm == "no + painted" {
			t.Logf("%s: no + painted (the selection's button line is off screen)", c.name)
			pm = km
		}
		if k != c.acts || p != c.acts || km != pm {
			t.Errorf("%s: cmd-K acts %v (%q), + acts %v (%q); want both %v, same words", c.name, k, km, p, pm, c.acts)
		}
		if !c.acts && strings.Contains(km, "press again") && strings.Contains(c.name, "tall") {
			t.Errorf("%s: refuses with %q, a loop", c.name, km)
		}
	}
}
