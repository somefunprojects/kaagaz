package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// Review of tf-seen1 (rev-tf-seen1): selection commands that rebuild the
// selection from a placed one. Whose a selection is must not hang on
// whether the command happened to keep its anchor (setSel's rule) or built
// a Set whole (setSelFirst: always his).

func revOpen(a, b int) func(*testing.T, *Workspace, *surface) {
	return func(t *testing.T, w *Workspace, s *surface) {
		if err := w.Open(s.h, "a.go", &wire.LineRange{From: a, To: b}); err != nil {
			t.Fatal(err)
		}
		s.frame()
	}
}

func revKey(w *Workspace, s *surface, st port.Stroke) {
	w.Event(s.h, st)
	s.frame()
}

func revCheck(t *testing.T, c tfSeenCase) {
	t.Helper()
	k, km := tfSeenRun(t, c, false)
	p, pm := tfSeenRun(t, c, true)
	if pm == "no + painted" {
		p, pm = k, km
	}
	if k != c.acts || p != c.acts {
		t.Errorf("%s: cmd-K acts %v (%q), + acts %v (%q); want %v", c.name, k, km, p, pm, c.acts)
	}
}

// Promise 2 / R90(2): a placed tall selection (host opened lines 10-90,
// never all on the screen) grown by expand selection (ctrl-cmd-shift-right).
// expandSel's setSel moves the anchor, so the grown selection, every byte
// of the placed one plus more, becomes his: cmd-K comments on lines never
// shown. (Grown from lines 1-80 instead, the anchor stays 0 and it stays
// placed: the same gesture gets two answers.)
func TestRevSeenExpandOfPlacedTallStaysPlaced(t *testing.T) {
	revCheck(t, tfSeenCase{"expand of host's lines 10-90", neonLines(120), func(t *testing.T, w *Workspace, s *surface) {
		revOpen(10, 90)(t, w, s)
		revKey(w, s, port.Stroke{Key: port.KeyRight, Mods: port.ModCtrl | port.ModCmd | port.ModShift})
		if m := w.FileEditor().Selections().Main(); m.Empty() {
			t.Fatalf("expand left no selection")
		}
	}, false})
}

// Same class through select-all-occurrences (cmd-shift-L): it rebuilds the
// selection with setSelFirst, which makes any Set his. The host selected a
// line wider than the view (its columns never shown, R90(2)); one press of
// cmd-shift-L ("no other occurrence") keeps the same range, now his, and
// cmd-K quotes columns never on the screen.
func TestRevSeenAllOccurrencesOfPlacedWideStaysPlaced(t *testing.T) {
	long := "var longIdent = \"" + strings.Repeat("x", 300) + "\"\nsecond line\n"
	revCheck(t, tfSeenCase{"cmd-shift-L on host's wide line", long, func(t *testing.T, w *Workspace, s *surface) {
		revOpen(1, 1)(t, w, s)
		before := w.FileEditor().Selections().Main()
		revKey(w, s, port.Stroke{Key: port.KeyRune, Rune: 'L', Mods: port.ModCmd | port.ModShift})
		if after := w.FileEditor().Selections().Main(); after.From() != before.From() || after.To() != before.To() {
			t.Fatalf("cmd-shift-L moved the main range %v -> %v", before, after)
		}
	}, false})
}
