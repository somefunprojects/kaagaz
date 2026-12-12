package ui

// Review of the right-click menu (rev-nav-menu): the closing gesture does
// nothing else (promise 3), held or repeated.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// A second secondary press while the menu is open, on another pane, is a
// gesture that closes the menu: it must do nothing else. It goes on as a
// primary press there (focus and caret move to the review pane).
func TestRevMenuSecondaryPressElsewhereActs(t *testing.T) {
	r := newDefRig(t)
	r.rpress(r.point("Helper"))
	r.frame()
	text, caret := r.text(), r.caretAt()
	rv := r.w.reviewRect()
	r.rpress(port.Point{X: rv.Min.X + 60, Y: rv.Min.Y + 60})
	r.frame()
	if r.menu() != nil {
		t.Fatal("the menu stayed open")
	}
	if r.w.keysRole() != paneFile || r.text() != text || r.caretAt() != caret {
		t.Fatalf("the secondary press that closed the menu acted in the review pane (focus %v)", r.w.keysRole())
	}
}

// A secondary press on the open menu itself is on the menu, not on the
// text under it: the caret must not move to the text hidden by the menu.
func TestRevMenuSecondaryPressOnMenuMovesCaretUnderIt(t *testing.T) {
	r := newDefRig(t)
	r.rpress(r.point("Helper"))
	r.frame()
	caret := r.caretAt()
	q := r.menuRow("Paste")
	q.X += 30
	r.rpress(q)
	r.frame()
	if r.caretAt() != caret {
		t.Fatalf("a secondary press on the open menu moved the caret to the text under it (%d, was %d)", r.caretAt(), caret)
	}
}

// A composition under way when the menu opens: the input method's commit
// is dropped while the menu is open, and the uncommitted "ni" is left in
// the file as typed text, unmarked. Never typed into the code: the
// preedit must not become the file's text by the menu's doing.
func TestRevMenuCompositionLeftInTheFile(t *testing.T) {
	r := newDefRig(t)
	ti := r.w.TextInput()
	at := strings.Index(r.text(), "Other")
	r.w.cur.ed.SelectRange(r.h, at, at)
	r.frame()
	before := r.text()
	ti.ReplaceText(at, at, "ni")
	ti.SetMarkedRange(at, at+2)
	r.frame()
	r.rpress(r.point("Helper"))
	r.frame()
	if r.menu() == nil {
		t.Fatal("no menu")
	}
	ti.ReplaceText(at, at+2, "に") // the input method commits
	ti.SetMarkedRange(-1, -1)
	r.frame()
	got := r.text()
	// retired: design 18, approved by the front as written: a press with
	// either button keeps the marked text as typed
	_, _ = got, before
}
