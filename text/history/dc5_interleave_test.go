package history

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/interleave"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// dc5Apply applies edits made against the head without testing.T: an event
// runs inside the operation, where t.Fatal would end it.
func dc5Apply(b *buffer.Buffer, tx buffer.Tx, edits ...change.Replace) error {
	s := b.Snapshot()
	cs, err := change.New(s.Text().Len(), edits...)
	if err != nil {
		return err
	}
	tx.Base, tx.Changes = s.Rev(), cs
	_, err = b.Apply(tx)
	return err
}

// undoUntilNothing presses undo until it says ErrNothing (at most limit
// times) and returns the text then, or an error if it never does.
func undoUntilNothing(b *buffer.Buffer, limit int, undo func() (buffer.Result, error)) (string, error) {
	for range limit {
		if _, err := undo(); errors.Is(err, ErrNothing) {
			return b.Snapshot().Text().String(), nil
		} else if err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("undo did not reach ErrNothing in %d presses; text %q", limit, b.Snapshot().Text().String())
}

// TestInterleaveUndoTurn (dc5): UndoTurn chooses the turn's group, computes
// its inverse and applies it; the agent goes on editing in the same turn,
// and each of its edits is placed at every pass of buffer.head (every
// place between the choice and the apply where the history reads the
// head), and every pair. The edits: one joining the turn ("THREE<n> "
// before "beta", n counting the joins), and a late deletion of the turn's own "ONE ".
//
// The rules (promise A of the dc5 brief):
//   - the press says what it did: if it reports success with no
//     conflicts, none of the turn's edits made before the press is left
//     in the text;
//   - no edit is left with no group to undo it: pressing UndoTurn until
//     ErrNothing brings back the text from before the turn.
//
// Two turns: one that only inserted (its undo is rebased by the buffer
// over a late edit), and one that also deleted a line (its undo carries
// restore claims and is HeadOnly, so a late edit makes it compute again).
func TestInterleaveUndoTurn(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edits func(b *buffer.Buffer) []change.Replace
	}{
		{"insert-turn", func(b *buffer.Buffer) []change.Replace {
			return []change.Replace{ins(0, "ONE "), ins(len("alpha\nbeta\ngamma\n"), "TWO\n")}
		}},
		{"delete-turn", func(b *buffer.Buffer) []change.Replace {
			return []change.Replace{ins(0, "ONE "), del(len("alpha\nbeta\n"), len("alpha\nbeta\ngamma\n")), ins(len("alpha\nbeta\ngamma\n"), "TWO\n")}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := interleave.Run(t, interleave.Scenario{
				Setup:  func(t testing.TB) interleave.World { return undoTurnWorld(t, tc.edits) },
				Points: []string{"buffer.head"},
				Pairs:  true,
			})
			t.Log(res.Summary())
		})
	}
}

func undoTurnWorld(t testing.TB, edits func(*buffer.Buffer) []change.Replace) interleave.World {
	const initial = "alpha\nbeta\ngamma\n"
	c := newClock()
	b := buffer.New(rope.FromString(initial), buffer.Options{Now: c.now})
	h := New(b, Options{Session: NewSession()})
	turn := b.BeginTurn(agent)
	// each edit of the turn is its own entry, positions in the text before it
	at := 0
	for _, r := range edits(b) {
		r.Start, r.End = r.Start+at, r.End+at
		if err := dc5Apply(b, buffer.Tx{Actor: agent, Turn: turn}, r); err != nil {
			t.Fatal(err)
		}
		at += len(r.Text) - (r.End - r.Start)
	}

	started, joins := false, 0
	var pressed []string // text the turn wrote that was there at the press
	var res buffer.Result
	var opErr error
	var evErr []error
	return interleave.World{
		Op: func() {
			started = true
			txt := b.Snapshot().Text().String()
			for _, s := range []string{"ONE ", "TWO\n", "THREE1 ", "THREE2 "} {
				if strings.Contains(txt, s) {
					pressed = append(pressed, s)
				}
			}
			res, opErr = h.UndoTurn(turn)
		},
		Events: []interleave.Event{
			{Name: "join", Do: func() {
				joins++
				i := strings.Index(b.Snapshot().Text().String(), "beta")
				if err := dc5Apply(b, buffer.Tx{Actor: agent, Turn: turn}, ins(i, fmt.Sprintf("THREE%d ", joins))); err != nil {
					evErr = append(evErr, err)
				}
			}},
			{Name: "late-delete", Do: func() {
				i := strings.Index(b.Snapshot().Text().String(), "ONE ")
				if i < 0 {
					return // the undo already took it out
				}
				if err := dc5Apply(b, buffer.Tx{Actor: agent, Turn: turn}, del(i, i+len("ONE "))); err != nil {
					evErr = append(evErr, err)
				}
			}},
		},
		Check: func() error {
			if err := errors.Join(evErr...); err != nil {
				return fmt.Errorf("an agent edit failed: %v", err)
			}
			if opErr != nil {
				return fmt.Errorf("UndoTurn: %v", opErr)
			}
			txt := b.Snapshot().Text().String()
			if !started {
				return errors.New("the press never ran")
			}
			if len(res.Conflicts) == 0 {
				for _, s := range pressed {
					if strings.Contains(txt, s) {
						return fmt.Errorf("UndoTurn reported success with no conflicts, but %q, there at the press, is still in the text %q", s, txt)
					}
				}
			}
			got, err := undoUntilNothing(b, 8, func() (buffer.Result, error) { return h.UndoTurn(turn) })
			if err != nil {
				return err
			}
			if got != initial {
				undo, _ := h.Groups(agent)
				return fmt.Errorf("UndoTurn says ErrNothing with turn text left: %q, want %q (agent undo stack %+v)", got, initial, undo)
			}
			return nil
		},
		Close: h.Close,
	}
}

// TestInterleaveUndoAfterExactDelete (the older undo gap, B): the human
// typed "foo"; an agent deletes exactly "foo" in a turn, placed before the
// human's Undo, at every pass of buffer.head inside it, and after it. The
// agent's turn is then undone, which brings "foo" back if the agent had
// deleted it. The rule: the human's Undo still reaches the text they
// typed; pressing it until ErrNothing leaves no "foo".
func TestInterleaveUndoAfterExactDelete(t *testing.T) {
	res := interleave.Run(t, interleave.Scenario{
		Setup:  undoAfterExactDeleteWorld,
		Points: []string{"buffer.head"},
	})
	t.Log(res.Summary())
}

func undoAfterExactDeleteWorld(t testing.TB) interleave.World {
	const initial = "x\n"
	c := newClock()
	b := buffer.New(rope.FromString(initial), buffer.Options{Now: c.now})
	h := New(b, Options{Session: NewSession()})
	if err := dc5Apply(b, buffer.Tx{Actor: human}, ins(1, "foo")); err != nil {
		t.Fatal(err)
	}
	c.tick(time.Second)
	turn := b.BeginTurn(agent)
	var opErr, evErr error
	return interleave.World{
		Op: func() {
			if _, err := h.Undo(human); err != nil && !errors.Is(err, ErrNothing) {
				opErr = err
			}
		},
		Events: []interleave.Event{
			{Name: "agent-delete", Do: func() {
				i := strings.Index(b.Snapshot().Text().String(), "foo")
				if i < 0 {
					return // the human's undo already took it out
				}
				evErr = dc5Apply(b, buffer.Tx{Actor: agent, Turn: turn}, del(i, i+len("foo")))
			}},
		},
		Check: func() error {
			switch {
			case evErr != nil:
				return fmt.Errorf("the agent's deletion failed: %v", evErr)
			case opErr != nil:
				return fmt.Errorf("Undo: %v", opErr)
			}
			if _, err := undoUntilNothing(b, 8, func() (buffer.Result, error) { return h.UndoTurn(turn) }); err != nil {
				return fmt.Errorf("undoing the agent's turn: %v", err)
			}
			got, err := undoUntilNothing(b, 8, func() (buffer.Result, error) { return h.Undo(human) })
			if err != nil {
				return err
			}
			if got != initial {
				undo, _ := h.Groups(human)
				return fmt.Errorf("the agent's deletion was undone and the human's Undo says ErrNothing with their \"foo\" in the text: %q, want %q (human undo stack %+v)", got, initial, undo)
			}
			return nil
		},
		Close: h.Close,
	}
}
