package view

import (
	"testing"
)

// Breaks Sentence 2.
// Typing text arrives through TextInputClient.ReplaceText rather than
// Event(port.Stroke), and Editor.ReplaceText never cancels the pending undo
// slot. After the person types a character, UndoPending remains true and the
// highlight stays painted on the old change.
func TestZZNeonAnchorS2TypingCancelsPendingUndo(t *testing.T) {
	_, ed, sf, frame, _ := holdView(t, false)

	sf.Type("a")
	frame()

	if ed.UndoPending() {
		t.Errorf("Sentence 2 broken: typing %q did not end the pending undo", "a")
	}
	if anyBG(sf.Grid(), -1, ed.Theme.Tints.UndoTarget) {
		t.Errorf("Sentence 2 broken: undo highlight remained painted after typing:\n%s", sf.Dump())
	}
}
