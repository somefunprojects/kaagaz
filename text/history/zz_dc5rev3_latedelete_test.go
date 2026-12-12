package history

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// dc5r3LateDeleteOwnText presses UndoTurn on a turn that wrote "ONE ",
// and has the agent, in the same turn, delete exactly
// that "ONE " after the press (the group is sealed) and before the inverse
// is applied: the late edit lands during the first carry of the walk
// (carryHook). It returns the result of that press.
func dc5r3LateDeleteOwnText(t *testing.T, b *buffer.Buffer, h *History, turn buffer.TurnID) buffer.Result {
	t.Helper()
	var fired bool
	hook := func(int) {
		if fired {
			return
		}
		fired = true
		i := strings.Index(text(b), "ONE ")
		editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, del(i, i+len("ONE ")))
	}
	carryHook.Store(&hook)
	res, err := h.UndoTurn(turn)
	carryHook.Store(nil)
	if err != nil {
		t.Fatalf("UndoTurn: %v", err)
	}
	if !fired {
		t.Fatal("setup: carryHook never fired")
	}
	t.Logf("first UndoTurn: conflicts %d, applied empty %v, text %q", len(res.Conflicts), res.Applied.IsEmpty(), text(b))
	return res
}

// TestDC5Rev3LateDeleteOfTurnTextComesBackInsertTurn: promises 1 and 2.
// The turn only inserted ("ONE " and "TWO\n"), so its undo is a plain
// rebasing Apply. Between the press and the Apply, the agent deletes its
// own "ONE " in the same turn: a late edit, its own group (sealed turn).
// The undo of the turn as it stood at the press is rebased over it; the
// buffer takes "delete ONE " as already made (coalesced), deletes "TWO\n",
// and the turn's group is retired. The next UndoTurn undoes the late
// group on its own, which puts "ONE " back. Then UndoTurn says ErrNothing:
// "ONE ", written by the turn, is in the text and no group holds it.
// Promise: pressing UndoTurn until ErrNothing brings back the text from
// before the turn, and no edit ends up in the text with no way to undo it.
func TestDC5Rev3LateDeleteOfTurnTextComesBackInsertTurn(t *testing.T) {
	const initial = "alpha\nbeta\ngamma\n"
	b, h, _ := setup(initial)
	defer h.Close()
	turn := b.BeginTurn(agent)
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(0, "ONE "))
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(len(text(b)), "TWO\n"))

	dc5r3LateDeleteOwnText(t, b, h, turn)

	if got := dc5r2UndoTurnUntilNothing(t, b, h, turn, 6); got != initial {
		undo, _ := h.Groups(agent)
		t.Fatalf("UndoTurn returned ErrNothing with the turn's text still in the text: %q, want %q (agent undo stack %+v)", got, initial, undo)
	}
}

// TestDC5Rev3LateDeleteOfTurnTextComesBackDeleteTurn: promises 1 and 2,
// on the HeadOnly path. The turn deleted a line and inserted "ONE ", so
// its undo carries restore claims and is HeadOnly. "ONE " is on another
// line, away from where the line goes back. The agent's late deletion of
// its own "ONE " makes the first attempt stale; the walk then
// carries the inverse over the late edit, takes "delete ONE " as already
// done (carry drops an identical deletion silently), puts the line back
// and retires the turn's group. Undoing the late group on its own puts
// "ONE " back, and UndoTurn then says ErrNothing.
func TestDC5Rev3LateDeleteOfTurnTextComesBackDeleteTurn(t *testing.T) {
	const initial = "alpha\nbeta\ngamma\n"
	b, h, _ := setup(initial)
	defer h.Close()
	turn := b.BeginTurn(agent)
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, del(0, len("alpha\n")))
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(strings.Index(text(b), "gamma"), "ONE "))

	dc5r3LateDeleteOwnText(t, b, h, turn)

	if got := dc5r2UndoTurnUntilNothing(t, b, h, turn, 6); got != initial {
		undo, _ := h.Groups(agent)
		t.Fatalf("UndoTurn returned ErrNothing with the turn's text still in the text: %q, want %q (agent undo stack %+v)", got, initial, undo)
	}
}
