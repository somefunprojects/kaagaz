package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// The Keys tab's filter box draws its own caret (keystab.go paintKeys):
// setting Theme.Caret must change it as it changes every other caret,
// and unsetting it must return it to You.
func TestZZRevFourColoursKeysTabCaret(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": "package a\n"})
	w.Event(s.h, port.FocusEvent{Focused: true})
	w.Run(s.h, CmdKeysList)
	s.frame()
	if w.Focus() != "keys" || w.CaretIn() != "keys" {
		t.Fatalf("premise: focus %q caret %q, want keys", w.Focus(), w.CaretIn())
	}
	w.SetTheme(view.Theme{SolidCaret: true, Caret: fourCaret})
	c := recFrameOf(s)
	th := w.Theme()
	isKeysCaret := func(r port.Rect) bool {
		return r.Dx() == max(1, th.Space.Divider) && r.Dy() == th.Space.NoticeRow-2*th.Space.Unit
	}
	if !anyFill(c, fourCaret, isKeysCaret) || anyFill(c, th.You, isKeysCaret) {
		t.Fatalf("Keys tab filter caret is not Caret %08x (still You %08x)", uint32(fourCaret), uint32(th.You))
	}
	w.SetTheme(view.Theme{SolidCaret: true})
	c = recFrameOf(s)
	th = w.Theme()
	if !anyFill(c, th.You, isKeysCaret) || anyFill(c, fourCaret, isKeysCaret) {
		t.Errorf("Caret unset: Keys tab filter caret did not return to You %08x", uint32(th.You))
	}
}
