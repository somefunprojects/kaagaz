package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Attack "typing in the box before the next frame": typed text lands, but
// the box's editing keys (backspace, arrows, cmd-A) are dropped without a
// word until the box has been painted once. cmd-F seeds the box with the
// selection, all selected; a backspace at once to clear it does nothing,
// and the next letters are typed after the seed instead of replacing it.
// (Older class: the comment box drops them before its first frame too.)
func TestZZRevFindEditKeysBeforeFirstFrame(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	w.cur.ed.SelectRange(s.h, 17, 21)
	s.frame()
	s.chord('f', 0) // the box holds "beta", selected
	s.press(port.KeyBackspace, 0)
	if q := w.inp.ed.Text(); q != "" {
		t.Errorf("backspace over the selected seed, before a frame: box %q, want empty", q)
	}
	s.press(port.KeyEscape, 0)
	s.frame()
	s.chord('f', 0)
	s.typ("delta")
	s.press(port.KeyLeft, 0)
	s.typ("X")
	if q := w.inp.ed.Text(); q != "deltXa" {
		t.Errorf("left then X, before a frame: box %q, want \"deltXa\"", q)
	}
}
