package history

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// dc5r2UndoTurnUntilNothing presses UndoTurn(turn) until it returns
// ErrNothing (at most limit times), the way the editor's "undo agent turn"
// does, and returns the text then. A press that reports conflicts counts
// as a press; any other error fails the test.
func dc5r2UndoTurnUntilNothing(t *testing.T, b *buffer.Buffer, h *History, turn buffer.TurnID, limit int) string {
	t.Helper()
	for i := 0; i < limit; i++ {
		res, err := h.UndoTurn(turn)
		if errors.Is(err, ErrNothing) {
			return text(b)
		}
		if err != nil {
			t.Fatalf("UndoTurn press %d: %v", i+1, err)
		}
		t.Logf("UndoTurn press %d: conflicts %d, applied empty %v, text %q", i+1, len(res.Conflicts), res.Applied.IsEmpty(), text(b))
	}
	t.Fatalf("UndoTurn did not reach ErrNothing in %d presses; text %q", limit, text(b))
	return ""
}

// TestDC5Rev2RefusedUndoTurnLeavesTurnBehindLaterGroup: Q1/Q5. The human
// types inside the agent's turn, so UndoTurn is refused (a conflict,
// nothing undone) and seals the turn's group for good. The agent goes on
// in the same turn: its edit starts a new group, which takes the turn's
// slot (h.turns). The human then takes their keystroke back, so the
// conflict is gone. UndoTurn now undoes the later group, which leaves the
// slot empty, and the next UndoTurn says the turn has no edits to undo
// (ErrNothing; the editor drops the turn: "that agent turn is already
// undone") while the turn's first edit is still in the text. (Before the
// seal this failed too, but visibly: the later edit joined the turn, the
// walk cached up to it kept the human's keystroke as a conflict, and
// UndoTurn stayed refused after the keystroke was taken back. The seal
// turns a refusal into a silent "nothing to undo".) Promise: undoing the
// turn until ErrNothing brings back the text before the turn.
func TestDC5Rev2RefusedUndoTurnLeavesTurnBehindLaterGroup(t *testing.T) {
	const initial = "x = 1\n"
	b, h, c := setup(initial)
	defer h.Close()
	turn := b.BeginTurn(agent)
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(len(text(b)), "y = 2\n"))

	c.tick(10 * time.Second)
	at := strings.Index(text(b), "2\n") + 1
	edit(t, b, human, ins(at, "3")) // "y = 23": inside the agent's text
	if res, err := h.UndoTurn(turn); err != nil || len(res.Conflicts) == 0 {
		t.Fatalf("setup: UndoTurn should be refused by the human's keystroke: res %+v err %v", res, err)
	}

	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(len(text(b)), "z = 3\n"))
	if _, err := h.Undo(human); err != nil {
		t.Fatalf("human Undo: %v", err)
	}
	if got, want := text(b), "x = 1\ny = 2\nz = 3\n"; got != want {
		t.Fatalf("setup: text %q, want %q", got, want)
	}

	if got := dc5r2UndoTurnUntilNothing(t, b, h, turn, 5); got != initial {
		undo, _ := h.Groups(agent)
		t.Fatalf("UndoTurn returned ErrNothing with the turn's edits still in the text: %q, want %q (agent undo stack %+v)", got, initial, undo)
	}
}

// TestDC5Rev2LateEditOnTurnTextOrphansTurn: Q1. The agent edits, in the
// same turn, text the turn itself wrote, after the press (the group is
// sealed) and before the inverse is applied. The sealed undo is refused
// with a conflict against the agent's own late edit, and the late edit
// takes the turn's slot. UndoTurn then undoes only the late edit, and the
// next UndoTurn says the turn has nothing left while its "ONE " is still
// in the text. Promise: undoing the turn until ErrNothing brings back the
// text before the turn.
func TestDC5Rev2LateEditOnTurnTextOrphansTurn(t *testing.T) {
	const initial = "alpha\nbeta\ngamma\n"
	b, h, _ := setup(initial)
	defer h.Close()
	turn := b.BeginTurn(agent)
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(0, "ONE "))

	var fired bool
	hook := func(int) {
		if fired {
			return
		}
		fired = true
		// "ONE " -> "ONCE ": the agent rewrites its own text in the turn.
		editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(len("ON"), "C"))
	}
	carryHook.Store(&hook)
	res, err := h.UndoTurn(turn)
	carryHook.Store(nil)
	if err != nil {
		t.Fatalf("UndoTurn: %v", err)
	}
	if !fired {
		t.Fatal("carryHook never fired")
	}
	t.Logf("first UndoTurn: conflicts %+v, text %q", res.Conflicts, text(b))

	if got := dc5r2UndoTurnUntilNothing(t, b, h, turn, 5); got != initial {
		undo, _ := h.Groups(agent)
		t.Fatalf("UndoTurn returned ErrNothing with the turn's edits still in the text: %q, want %q (agent undo stack %+v)", got, initial, undo)
	}
}
