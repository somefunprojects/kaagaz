package history

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// TestDC5RevConflictAfterCommittedUndoMisreports: the undo of the turn is
// committed; then the agent joins the turn and the human types inside the
// agent's new text, so the second pass conflicts. UndoTurn reports the
// conflict with an empty Applied, as if nothing was undone (DECISIONS 6:
// "an undo that conflicts does nothing"), while its first pass already
// took the turn's "ONE " out of the text. Promise: what UndoTurn returns
// says what it did: either the text still has the turn's edits, or
// Applied is not empty.
func TestDC5RevConflictAfterCommittedUndoMisreports(t *testing.T) {
	const initial = "alpha\nbeta\ngamma\n"
	b, h, _ := setup(initial)
	defer h.Close()
	turn := b.BeginTurn(agent)
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(0, "ONE "))

	fired, errs := dc5rJoinAfterUndo(b, h, turn, func(after buffer.Rev) error {
		s, _ := b.SnapshotAt(after)
		i := strings.Index(s.Text().String(), "THREE")
		_, err := dc5rApply(b, buffer.Tx{Actor: human, Base: after}, ins(i+len("THR"), "X"))
		return err
	})
	res, err := h.UndoTurn(turn)
	if err != nil {
		t.Fatalf("UndoTurn: %v", err)
	}
	if !fired() || len(errs()) > 0 {
		t.Fatalf("joining edits: fired=%v errs=%v", fired(), errs())
	}
	got := text(b)
	t.Logf("text %q, conflicts %d, applied empty %v", got, len(res.Conflicts), res.Applied.IsEmpty())
	if len(res.Conflicts) > 0 && res.Applied.IsEmpty() && !strings.HasPrefix(got, "ONE ") {
		t.Fatalf("UndoTurn reported %d conflicts and nothing applied, but it took the turn's \"ONE \" out: text %q", len(res.Conflicts), got)
	}
}
