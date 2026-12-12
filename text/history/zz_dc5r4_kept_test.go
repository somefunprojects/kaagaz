package history

import (
	"runtime/debug"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/yield"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// TestDC5R4CachedDoneKeepsZombieGroupForever (BIG, Q2/Q4, Promise A/B):
// An agent turn writes "ONE " (rev 1); the human deletes "ONE " (rev 2);
// the agent then writes "TWO " (rev 3) and deletes "TWO " (rev 4) in the
// same turn. inverse(g) walks [1, 3, 4], drops rev 1 at carry(1, 2) with
// done=true, cancels rev 3 and rev 4, and caches g.inv=empty, g.invRev=4,
// g.done=true on g.
// When the human undoes rev 2 ("ONE " comes back), UndoTurn(turn) never
// removes "ONE " AND never retires g (returning Applied:empty, err:nil
// forever because g.done stays true), while Undo(agent) skips g and returns
// ErrNothing with "ONE " in the text.
func TestDC5R4CachedDoneKeepsZombieGroupForever(t *testing.T) {
	const initial = "x\n"
	b, h, _ := setup(initial)
	defer h.Close()

	turn := b.BeginTurn(agent)
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(0, "ONE "))
	edit(t, b, human, del(0, len("ONE ")))
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(len(text(b)), "TWO "))
	i := strings.Index(text(b), "TWO ")
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, del(i, i+len("TWO ")))

	// Prime the cache and verify UndoTurn keeps g as a zombie.
	if res, err := h.UndoTurn(turn); err != nil || len(res.Conflicts) > 0 {
		t.Fatalf("first UndoTurn: %+v %v", res, err)
	}
	// Human undoes its deletion: "ONE " is back in the buffer.
	if res, err := h.Undo(human); err != nil || len(res.Conflicts) > 0 {
		t.Fatalf("human Undo: %+v %v", res, err)
	}
	if got := text(b); got != "ONE x\n" {
		t.Fatalf("setup: text %q, want %q", got, "ONE x\n")
	}

	got, err := undoUntilNothing(b, 6, func() (buffer.Result, error) { return h.UndoTurn(turn) })
	if err != nil {
		t.Fatalf("UndoTurn looped or failed with \"ONE \" in buffer: %v", err)
	}
	if got != initial {
		t.Fatalf("UndoTurn reached ErrNothing with %q, want %q", got, initial)
	}
}

// TestDC5R4AttemptLimitSkipsLiveGroup (BIG, Q1/Q2):
// Agent has an older group g0 ("ZERO\n") and a newer turn T ("ONE ").
// During Undo(agent), on each of attempts 0..3 (right after inverse(g) reads
// g.Entries), the agent deletes its own previous word in T and inserts the
// next ("TWO ", "THREE ", "FOUR ", "FIVE "). On attempt 3, Apply coalesces
// the delete so revert returns (Applied: empty, kept: true, err: nil) even
// though g grew and still owns "FIVE ". top() treats kept==true as "already
// undone by someone else", skips T, and undoes the older group g0 ("ZERO\n")
// while "FIVE " stays in the buffer.
func TestDC5R4AttemptLimitSkipsLiveGroup(t *testing.T) {
	const initial = "alpha\nbeta\ngamma\n"
	b, h, c := setup(initial)
	defer h.Close()

	edit(t, b, agent, ins(0, "ZERO\n"))
	c.tick(10 * 1e9)
	turn := b.BeginTurn(agent)
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(len(text(b)), "ONE "))

	words := []string{"ONE ", "TWO ", "THREE ", "FOUR ", "FIVE "}
	anchors := []string{"beta", "gamma", "beta", "gamma"}
	step := 0
	inHook := false
	defer yield.Set(t, func(point string) {
		if inHook || point != "buffer.head" || step >= 4 {
			return
		}
		if !strings.Contains(string(debug.Stack()), "(*History).inverse") {
			return
		}
		inHook = true
		defer func() { inHook = false }()
		prev, next, anchor := words[step], words[step+1], anchors[step]
		step++
		s := text(b)
		i := strings.Index(s, prev)
		if i < 0 {
			return
		}
		if _, err := dc5rApply(b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, del(i, i+len(prev))); err != nil {
			t.Errorf("agent del %q: %v", prev, err)
			return
		}
		j := strings.Index(text(b), anchor)
		if _, err := dc5rApply(b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(j, next)); err != nil {
			t.Errorf("agent ins %q: %v", next, err)
		}
	})()

	res, err := h.Undo(agent)
	if err != nil {
		t.Fatalf("Undo(agent): %v", err)
	}
	if step != 4 {
		t.Fatalf("setup: expected 4 attempt injections, got %d", step)
	}
	got := text(b)
	if !strings.Contains(got, "ZERO\n") && strings.Contains(got, "FIVE ") {
		t.Fatalf("Undo(agent) skipped top turn T (which still has \"FIVE \") and undid older group g0 (\"ZERO\\n\"): text %q, res %+v", got, res)
	}
}

// TestDC5R4AttemptLimitReportsEmptySuccessWithEditsLeft (SMALL, Q1):
// Turn T starts net-empty (ins "a", del "a"). During Undo(agent), on
// attempts 0..2 the agent appends net-empty edits to T; on attempt 3 it
// appends "KEEP ". revert exhausts attempt < 3 and returns
// (Applied: empty, Conflicts: nil, kept: false, err: nil) with g still on
// the stack. top() hits `!kept && h.onStack(g)` and returns that empty
// result with err == nil (violating "either changes the text, reports
// conflicts, or returns ErrNothing") while "KEEP " is left in the buffer.
func TestDC5R4AttemptLimitReportsEmptySuccessWithEditsLeft(t *testing.T) {
	const initial = "alpha\n"
	b, h, _ := setup(initial)
	defer h.Close()

	turn := b.BeginTurn(agent)
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(0, "a"))
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, del(0, 1))

	step := 0
	inHook := false
	defer yield.Set(t, func(point string) {
		if inHook || point != "buffer.head" || step >= 4 {
			return
		}
		if !strings.Contains(string(debug.Stack()), "(*History).inverse") {
			return
		}
		inHook = true
		defer func() { inHook = false }()
		step++
		if step < 4 {
			dc5rApply(b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(0, "x"))
			dc5rApply(b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, del(0, 1))
			return
		}
		dc5rApply(b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(0, "KEEP "))
	})()

	res, err := h.Undo(agent)
	if step != 4 {
		t.Fatalf("setup: expected 4 attempt injections, got %d", step)
	}
	if err == nil && res.Applied.IsEmpty() && len(res.Conflicts) == 0 && strings.Contains(text(b), "KEEP ") {
		t.Fatalf("Undo(agent) returned empty Applied with no error and no conflicts while turn text %q is in buffer", text(b))
	}
}
