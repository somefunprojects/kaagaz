package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// TestDC5R5F4SuccessShowsNoAgentTurnMessage (SMALL, Q4):
// view/agent.go:86 sets e.msg = "no agent turn to undo" before trying any
// turn, and undoTurn never clears e.msg on success. Every successful F4 press
// leaves "no agent turn to undo" (or "that agent turn is already undone" when
// an earlier deleted turn was skipped) as a warning in the status bar.
func TestDC5R5F4SuccessShowsNoAgentTurnMessage(t *testing.T) {
	t.Run("plain", func(t *testing.T) {
		x := newHarness(t, "alpha\nbeta\n")
		x.do("agent.simulateEdit")
		x.do("agent.undoTurn")
		x.wantText("alpha\nbeta\n")
		if msg, warn := x.ed.StatusText(); warn || x.ed.Message() != "" {
			t.Fatalf("successful F4 left warning in status bar: msg=%q status=%q warn=%v", x.ed.Message(), msg, warn)
		}
	})

	t.Run("after-skipped-deleted-turn", func(t *testing.T) {
		x := newHarness(t, "alpha\nbeta\n")
		if _, err := x.ed.AgentReplace(0, 0, "ONE\n"); err != nil {
			t.Fatal(err)
		}
		if _, err := x.ed.AgentReplace(len(x.text()), len(x.text()), "TWO\n"); err != nil {
			t.Fatal(err)
		}
		// Human deletes exactly "TWO\n" (turn 2).
		s := x.text()
		i := strings.Index(s, "TWO\n")
		cs, err := change.New(len(s), change.Replace{Start: i, End: i + len("TWO\n"), Text: ""})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := x.doc.Buf.Apply(buffer.Tx{Actor: Human, Base: x.doc.Buf.Snapshot().Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		x.ed.sync()

		// F4 skips deleted turn 2 and undoes turn 1 ("ONE\n").
		x.do("agent.undoTurn")
		x.wantText("alpha\nbeta\n")
		if msg, warn := x.ed.StatusText(); warn || x.ed.Message() != "" {
			t.Fatalf("successful F4 after skipping deleted turn left warning: msg=%q status=%q warn=%v", x.ed.Message(), msg, warn)
		}
	})
}

// TestDC5R5F4StopsOnNetEmptyTurn (BIG, Q4):
// An older agent turn T1 wrote "ONE\n" (live in the buffer). A newer agent
// turn T2 wrote "x" and deleted "x" (net-empty). Pressing F4 calls
// UndoTurn(T2), which retires T2's group and returns (Applied: empty, err: nil).
// undoTurn treats err == nil with no conflicts as success and stops, so F4
// changes nothing and never reaches T1 on that press.
func TestDC5R5F4StopsOnNetEmptyTurn(t *testing.T) {
	const initial = "alpha\nbeta\n"
	x := newHarness(t, initial)
	b := x.doc.Buf

	if _, err := x.ed.AgentReplace(0, 0, "ONE\n"); err != nil {
		t.Fatal(err)
	}
	// Turn 2: inserts "x" and deletes "x" (net-empty).
	t2 := b.BeginTurn(Agent)
	apply := func(r change.Replace) {
		s := b.Snapshot()
		cs, err := change.New(s.Text().Len(), r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.Apply(buffer.Tx{Actor: Agent, Base: s.Rev(), Turn: t2, Changes: cs}); err != nil {
			t.Fatal(err)
		}
	}
	apply(change.Replace{Start: 0, End: 0, Text: "x"})
	apply(change.Replace{Start: 0, End: 1, Text: ""})
	b.EndTurn(t2)
	x.ed.sync()
	x.wantText("ONE\n" + initial)

	// One F4 press should undo T1 ("ONE\n"), not stop on net-empty T2.
	x.do("agent.undoTurn")
	if got := x.text(); got != initial {
		t.Fatalf("F4 stopped on net-empty turn T2 without undoing T1: text %q, want %q (msg %q)", got, initial, x.ed.Message())
	}
}
