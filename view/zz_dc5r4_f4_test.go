package view

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/interleave"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// TestDC5R4F4DropsKeptAgentTurn (BIG, Q3/Promise B):
// The agent inserts a block in a turn (AgentReplace, as F2 does). The human
// deletes exactly what the agent inserted. The user presses F4
// (agent.undoTurn): history keeps the turn's group (kept=true) and returns
// (Applied: empty, Conflicts: nil, err: nil), but view/agent.go:103 pops the
// turn from e.agent.turns anyway and reports success. When the human undoes
// their deletion, the agent's text comes back, and pressing F4 says "no
// agent turn to undo" even though History.UndoTurn would still undo it.
func TestDC5R4F4DropsKeptAgentTurn(t *testing.T) {
	const initial = "alpha\nbeta\n"
	x := newHarness(t, initial)
	const block = "AGENT\n"
	if res, err := x.ed.AgentReplace(0, 0, block); err != nil || len(res.Conflicts) > 0 {
		t.Fatalf("AgentReplace: %+v %v", res, err)
	}
	x.wantText(block + initial)

	// Human deletes exactly what the agent inserted.
	cs, err := change.New(x.doc.Buf.Snapshot().Text().Len(), change.Replace{Start: 0, End: len(block), Text: ""})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.doc.Buf.Apply(buffer.Tx{Actor: Human, Base: x.doc.Buf.Snapshot().Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	x.ed.sync()
	x.wantText(initial)

	// F4 while the agent's text is deleted by the human.
	x.do("agent.undoTurn")

	// Human undoes their deletion: the agent's text comes back.
	x.do("edit.undo")
	x.wantText(block + initial)

	// F4 must still reach the agent's turn.
	x.do("agent.undoTurn")
	if got := x.text(); got != initial {
		t.Fatalf("after F4 with agent turn restored: text %q, want %q (msg %q)", got, initial, x.ed.Message())
	}
}

// TestDC5R4F4DropsTurnWithLateJoin (Q3):
// An open agent turn is on e.agent.turns. While F4 (undoAgentTurn) runs, a
// late edit joins the same turn. History keeps the late edit in the turn's
// group for the next UndoTurn, but view/agent.go:103 drops the turn from
// e.agent.turns unconditionally after the first UndoTurn succeeds, so a
// second F4 says "no agent turn to undo" while the late edit stays in the
// editor.
func TestDC5R4F4DropsTurnWithLateJoin(t *testing.T) {
	res := interleave.Run(t, interleave.Scenario{
		Setup:  dc5r4F4LateJoinWorld,
		Points: []string{"buffer.head"},
	})
	t.Log(res.Summary())
}

func dc5r4F4LateJoinWorld(t testing.TB) interleave.World {
	const initial = "alpha\nbeta\ngamma\n"
	x := newHarness(t.(*testing.T), initial)
	b := x.doc.Buf
	turn := b.BeginTurn(Agent)
	apply := func(pos int, txt string) error {
		s := b.Snapshot()
		cs, err := change.New(s.Text().Len(), change.Replace{Start: pos, End: pos, Text: txt})
		if err != nil {
			return err
		}
		_, err = b.Apply(buffer.Tx{Actor: Agent, Base: s.Rev(), Turn: turn, Changes: cs})
		return err
	}
	if err := apply(0, "ONE "); err != nil {
		t.Fatal(err)
	}
	x.ed.agent.turns = append(x.ed.agent.turns, turn)
	x.ed.sync()

	var evErr error
	return interleave.World{
		Op: func() {
			x.ed.undoAgentTurn()
		},
		Events: []interleave.Event{
			{Name: "join", Do: func() {
				i := strings.Index(b.Snapshot().Text().String(), "beta")
				evErr = apply(i, "THREE ")
			}},
		},
		Check: func() error {
			if evErr != nil {
				return fmt.Errorf("late join: %v", evErr)
			}
			// Press F4 again until nothing is left.
			for range 4 {
				if x.ed.undoAgentTurn() {
					continue
				}
				break
			}
			if got := b.Snapshot().Text().String(); got != initial {
				return fmt.Errorf("F4 stopped with late join still in text: %q, want %q (msg %q)", got, initial, x.ed.Message())
			}
			return nil
		},
	}
}
