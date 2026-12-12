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

// TestDC5R5UndoTurnNetEmptyNewerGroupReportsSuccessWithEditsLeft (BIG, Q1):
// Turn T has an older live group g1 ("ONE ") and a newer group g2 ("TWO ")
// split by an intervening human exact delete (later undone, so "ONE " is back
// in the text before the press). When the agent deletes "TWO " in turn T
// (either before UndoTurn or at buffer.head during UndoTurn), g2 becomes
// net-empty. UndoTurn picks g2, UndoGroup retires g2 and returns
// (Applied: empty, Conflicts: nil, err: nil), and UndoTurn returns that empty
// success because it only loops on ErrNothing—leaving "ONE " (there at the
// press) untouched in the text.
func TestDC5R5UndoTurnNetEmptyNewerGroupReportsSuccessWithEditsLeft(t *testing.T) {
	res := interleave.Run(t, interleave.Scenario{
		Setup:  dc5r5NetEmptyNewerGroupWorld,
		Points: []string{"buffer.head"},
	})
	t.Log(res.Summary())
}

func dc5r5NetEmptyNewerGroupWorld(t testing.TB) interleave.World {
	const initial = "alpha\nbeta\ngamma\n"
	c := newClock()
	b := buffer.New(rope.FromString(initial), buffer.Options{Now: c.now})
	h := New(b, Options{Session: NewSession()})
	turn := b.BeginTurn(agent)

	// g1: "ONE "
	if err := dc5r5Apply(b, buffer.Tx{Actor: agent, Turn: turn}, ins(0, "ONE ")); err != nil {
		t.Fatal(err)
	}
	// Human deletes "ONE ", so the agent's next edit starts a second group g2.
	if err := dc5r5Apply(b, buffer.Tx{Actor: human}, del(0, len("ONE "))); err != nil {
		t.Fatal(err)
	}
	// g2: "TWO "
	if err := dc5r5Apply(b, buffer.Tx{Actor: agent, Turn: turn}, ins(b.Snapshot().Text().Len(), "TWO ")); err != nil {
		t.Fatal(err)
	}
	// Human undoes its deletion: "ONE " is back in the text alongside "TWO ".
	if _, err := h.Undo(human); err != nil {
		t.Fatal(err)
	}

	var res buffer.Result
	var opErr, evErr error
	return interleave.World{
		Op: func() {
			res, opErr = h.UndoTurn(turn)
		},
		Events: []interleave.Event{
			{Name: "agent-delete-two", Do: func() {
				s := b.Snapshot().Text().String()
				i := strings.Index(s, "TWO ")
				if i < 0 {
					return
				}
				evErr = dc5r5Apply(b, buffer.Tx{Actor: agent, Turn: turn}, del(i, i+len("TWO ")))
			}},
		},
		Check: func() error {
			if evErr != nil {
				return fmt.Errorf("agent delete failed: %v", evErr)
			}
			if opErr != nil {
				return fmt.Errorf("UndoTurn: %v", opErr)
			}
			txt := b.Snapshot().Text().String()
			if len(res.Conflicts) == 0 && res.Applied.IsEmpty() && strings.Contains(txt, "ONE ") {
				return fmt.Errorf("UndoTurn reported success with no conflicts and empty Applied while turn's \"ONE \" is still in text %q", txt)
			}
			got, err := dc5r5UndoUntilNothing(b, 8, func() (buffer.Result, error) { return h.UndoTurn(turn) })
			if err != nil {
				return err
			}
			if got != initial {
				return errors.New("UndoTurn left turn text behind: " + got)
			}
			return nil
		},
		Close: h.Close,
	}
}
