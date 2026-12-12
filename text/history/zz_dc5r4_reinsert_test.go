package history

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/interleave"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// TestDC5R4UndoTurnReinsertsUndoneText (BIG, Q1, Promise A):
// An agent turn writes "ONE ". UndoTurn computes its inverse (delete "ONE ")
// at rev 1. Before Apply reads the head:
//   - the human deletes "ONE " (rev 2);
//   - the agent adds "THREE " to the same turn (rev 3);
//   - the human puts "ONE " back (rev 4, same net effect as undoing rev 2).
//
// Because rev 2 and rev 4 cancel in the buffer's one-shot rebase, Apply
// commits rev 5 (delete "ONE "), and onApply appends rev 5 to the turn's
// group g ([1, 3, 5]). Because g grew, g stays on the stack; "ONE " is now
// gone from the buffer.
// On the next UndoTurn, inverse(g) splits (1, 5) at rev 3: carry(1, 2) sees
// only rev 2 (human's delete) and drops rev 1's delete as already done,
// without seeing rev 4. Then rev 5 (the first undo) composes its inverse
// (insert "ONE ") onto an inverse that no longer has rev 1's delete!
// With zero conflicts, the second UndoTurn deletes "THREE ", PUTS "ONE "
// BACK INTO THE BUFFER, and retires g. The next UndoTurn returns ErrNothing
// while "ONE " is back in the buffer with no group to undo it.
func TestDC5R4UndoTurnReinsertsUndoneText(t *testing.T) {
	res := interleave.Run(t, interleave.Scenario{
		Setup:  dc5r4ReinsertWorld,
		Points: []string{"buffer.head"},
	})
	t.Log(res.Summary())
}

func dc5r4ReinsertWorld(t testing.TB) interleave.World {
	const initial = "alpha\nbeta\ngamma\n"
	c := newClock()
	b := buffer.New(rope.FromString(initial), buffer.Options{Now: c.now})
	h := New(b, Options{Session: NewSession()})
	turn := b.BeginTurn(agent)
	if err := dc5Apply(b, buffer.Tx{Actor: agent, Turn: turn}, ins(0, "ONE ")); err != nil {
		t.Fatal(err)
	}

	var opErr error
	var evErr error
	var afterFirst string
	return interleave.World{
		Op: func() {
			_, opErr = h.UndoTurn(turn)
			afterFirst = b.Snapshot().Text().String()
		},
		Events: []interleave.Event{
			{Name: "human-del-join-restore", Do: func() {
				if i := strings.Index(b.Snapshot().Text().String(), "ONE "); i >= 0 {
					if err := dc5Apply(b, buffer.Tx{Actor: human}, del(i, i+len("ONE "))); err != nil {
						evErr = err
						return
					}
				} else {
					return
				}
				i := strings.Index(b.Snapshot().Text().String(), "beta")
				if err := dc5Apply(b, buffer.Tx{Actor: agent, Turn: turn}, ins(i, "THREE ")); err != nil {
					evErr = err
					return
				}
				if err := dc5Apply(b, buffer.Tx{Actor: human}, ins(0, "ONE ")); err != nil {
					evErr = err
				}
			}},
		},
		Check: func() error {
			if evErr != nil {
				return fmt.Errorf("event edit failed: %v", evErr)
			}
			if opErr != nil {
				return fmt.Errorf("UndoTurn: %v", opErr)
			}
			// Isolate the new dc5 bug from the known limit (drop between
			// own entries before Op): only assert when the first UndoTurn
			// actually removed "ONE " from the buffer.
			if strings.Contains(afterFirst, "ONE ") {
				return nil
			}
			got, err := undoUntilNothing(b, 8, func() (buffer.Result, error) { return h.UndoTurn(turn) })
			if err != nil {
				return err
			}
			if got != initial {
				undo, _ := h.Groups(agent)
				return fmt.Errorf("first UndoTurn removed \"ONE \" (%q), then subsequent UndoTurn put it back and retired the group: %q, want %q (agent undo stack %+v)", afterFirst, got, initial, undo)
			}
			return nil
		},
		Close: h.Close,
	}
}

// TestDC5R4UndoTurnGluedEditStrandsLateJoin (BIG, Q1, Promise A):
// An agent turn writes "ONE ". UndoTurn computes its inverse (delete "ONE ")
// at rev 1 (no restore spans, so not HeadOnly). Before Apply reads the head:
//   - the human inserts "X" at offset 0, glued to "ONE " (rev 2);
//   - the agent adds "THREE " to the same turn (rev 3).
//
// Buffer rebase does not check glued word seams on untrimmed deletions, so
// Apply commits rev 4 (delete "ONE "), and onApply appends rev 4 to g
// ([1, 3, 4]). g stays on the stack because it grew.
// Then the human undoes "X" so no human text remains in the buffer.
// Now UndoTurn walks g ([1, 3, 4]): carry(1, 2) sees rev 2 glued to "ONE ",
// records a conflict in g.conflicts (cached at rev 4) and drops rev 1's
// delete; rev 4's inverse (insert "ONE ") then composes into g.inv without
// canceling. UndoTurn is permanently refused on a phantom conflict for
// already-undone "ONE ", PreviewTop predicts re-inserting "ONE ", and
// "THREE " can never be undone.
func TestDC5R4UndoTurnGluedEditStrandsLateJoin(t *testing.T) {
	res := interleave.Run(t, interleave.Scenario{
		Setup:  dc5r4GluedLateJoinWorld,
		Points: []string{"buffer.head"},
		Pairs:  true,
	})
	t.Log(res.Summary())
}

func dc5r4GluedLateJoinWorld(t testing.TB) interleave.World {
	const initial = "alpha\nbeta\ngamma\n"
	c := newClock()
	b := buffer.New(rope.FromString(initial), buffer.Options{Now: c.now})
	h := New(b, Options{Session: NewSession()})
	turn := b.BeginTurn(agent)
	if err := dc5Apply(b, buffer.Tx{Actor: agent, Turn: turn}, ins(0, "ONE ")); err != nil {
		t.Fatal(err)
	}

	var res buffer.Result
	var opErr error
	var evErr []error
	var afterFirst string
	return interleave.World{
		Op: func() {
			res, opErr = h.UndoTurn(turn)
			afterFirst = b.Snapshot().Text().String()
		},
		Events: []interleave.Event{
			{Name: "human-glue", Do: func() {
				if err := dc5Apply(b, buffer.Tx{Actor: human}, ins(0, "X")); err != nil {
					evErr = append(evErr, err)
				}
			}},
			{Name: "join", Do: func() {
				i := strings.Index(b.Snapshot().Text().String(), "beta")
				if err := dc5Apply(b, buffer.Tx{Actor: agent, Turn: turn}, ins(i, "THREE ")); err != nil {
					evErr = append(evErr, err)
				}
			}},
		},
		Check: func() error {
			if err := errors.Join(evErr...); err != nil {
				return fmt.Errorf("event edit failed: %v", err)
			}
			if opErr != nil {
				return fmt.Errorf("UndoTurn: %v", opErr)
			}
			// Isolate the new dc5 bug from the older known limit
			// (TestDC5Rev2RefusedUndoTurnLeavesTurnBehindLaterGroup): only
			// check orders where the first UndoTurn actually succeeded and
			// removed "ONE ".
			if len(res.Conflicts) > 0 || strings.Contains(afterFirst, "ONE ") {
				return nil
			}
			// Human takes back "X": no human edits remain in the buffer.
			if _, err := undoUntilNothing(b, 4, func() (buffer.Result, error) { return h.Undo(human) }); err != nil {
				return fmt.Errorf("human Undo: %v", err)
			}
			got, err := undoUntilNothing(b, 8, func() (buffer.Result, error) { return h.UndoTurn(turn) })
			if err != nil {
				return fmt.Errorf("after first UndoTurn removed \"ONE \" (%q) and human undid \"X\": %v", afterFirst, err)
			}
			if got != initial {
				undo, _ := h.Groups(agent)
				return fmt.Errorf("UndoTurn reached ErrNothing with turn text left: %q, want %q (agent undo stack %+v)", got, initial, undo)
			}
			return nil
		},
		Close: h.Close,
	}
}
