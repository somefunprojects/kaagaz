package history

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// TestDC5RevLoopUnboundedUnderSteadyJoins: Q1. An agent that keeps adding
// to its turn while the undo computes the inverse (one edit during every
// walk) is chased forever: each pass sees the group grew before Apply and
// starts again, with no attempt counted, holding opMu all the while. The
// agent here stops after 1000 edits only so the test ends. Promise: the
// undo's retries are bounded (the brief's "up to 3 stale retries"); it
// returns after at most a handful of passes, whatever the agent does, and
// the text stays sound: undoing until ErrNothing brings back the text
// before the turn.
func TestDC5RevLoopUnboundedUnderSteadyJoins(t *testing.T) {
	const initial = "alpha\nbeta\ngamma\n"
	const stopAt, bound = 1000, 20
	b, h, _ := setup(initial)
	defer h.Close()
	turn := b.BeginTurn(agent)
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(0, "ONE "))

	var joins atomic.Int32
	var joinErr atomic.Pointer[error]
	hook := func(int) {
		if joins.Load() >= stopAt {
			return
		}
		joins.Add(1)
		i := strings.Index(text(b), "gamma")
		if _, err := dc5rApply(b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(i, "x ")); err != nil {
			joinErr.Store(&err)
		}
	}
	carryHook.Store(&hook)
	_, err := h.UndoTurn(turn)
	carryHook.Store(nil)
	if p := joinErr.Load(); p != nil {
		t.Fatalf("agent edit: %v", *p)
	}
	n := joins.Load()
	t.Logf("UndoTurn returned err=%v after %d agent edits during its walks", err, n)
	if n > bound {
		t.Errorf("UndoTurn chased %d edits joining the turn before returning; want at most %d (the agent stopped only at %d)", n, bound, stopAt)
	}
	for i := 0; i < 10; i++ {
		if _, err := h.UndoTurn(turn); errors.Is(err, ErrNothing) {
			break
		}
	}
	if got := text(b); got != initial {
		t.Errorf("after undoing until ErrNothing: %q, want %q", got, initial)
	}
}
