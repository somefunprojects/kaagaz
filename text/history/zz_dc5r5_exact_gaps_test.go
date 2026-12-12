package history

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// TestDC5R5ExactReplacementRevertStrandsLatestEntry (BIG, Q1/Q5):
// Turn T's sole (and latest) entry replaces "alpha" with "ALPHA". The human
// replaces "ALPHA" back with "alpha" (the exact inverse, which carry drops as
// already done). The agent makes another edit in turn T. joinable checks
// spans[i].lo == spans[i].hi after MapRange(Left, Right), which is false for
// a replacement (span stays [0, 5)), so the second edit joins g. UndoTurn
// drops the first entry as done, undoes the second, and retires g. When the
// human undoes its replacement, "ALPHA" comes back with no group to undo it.
func TestDC5R5ExactReplacementRevertStrandsLatestEntry(t *testing.T) {
	const initial = "alpha\nbeta\n"
	b, h, _ := setup(initial)
	defer h.Close()

	turn := b.BeginTurn(agent)
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, change.Replace{Start: 0, End: len("alpha"), Text: "ALPHA"})
	// Human reverts the replacement exactly.
	edit(t, b, human, change.Replace{Start: 0, End: len("ALPHA"), Text: "alpha"})
	// Agent continues its turn.
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(len(text(b)), "TWO\n"))

	if _, err := dc5r5UndoUntilNothing(b, 6, func() (buffer.Result, error) { return h.UndoTurn(turn) }); err != nil {
		t.Fatalf("first UndoTurn: %v", err)
	}
	// Human undoes its reversion: the agent's "ALPHA" comes back.
	if res, err := h.Undo(human); err != nil || len(res.Conflicts) > 0 {
		t.Fatalf("human Undo: %+v %v", res, err)
	}
	if !strings.HasPrefix(text(b), "ALPHA\n") {
		t.Fatalf("setup: expected \"ALPHA\" back, got %q", text(b))
	}

	got, err := dc5r5UndoUntilNothing(b, 6, func() (buffer.Result, error) { return h.UndoTurn(turn) })
	if err != nil {
		t.Fatalf("UndoTurn after human undo: %v", err)
	}
	if got != initial {
		undo, _ := h.Groups(agent)
		t.Fatalf("UndoTurn returned ErrNothing with agent's \"ALPHA\" stranded: %q, want %q (agent undo stack %+v)", got, initial, undo)
	}
}

// TestDC5R5GroupJoinAfterExactDeleteStrandsText (BIG, Q2/Q5):
// The human inserts "foo"; the agent deletes exactly "foo"; the human's next
// edit uses buffer.GroupJoin (as view/autoindent.go, view/ime.go, and
// view/state.go do). joinable returns g at `case e.Group == buffer.GroupJoin`
// before checking whether g's latest text was deleted. The edit joins g, Undo
// drops "foo" as done and retires g, and undoing the agent's deletion brings
// "foo" back with no group to undo it.
func TestDC5R5GroupJoinAfterExactDeleteStrandsText(t *testing.T) {
	const initial = "x\n"
	b, h, c := setup(initial)
	defer h.Close()

	edit(t, b, human, ins(1, "foo"))
	turn := b.BeginTurn(agent)
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, del(1, 4))
	c.tick(50 * time.Millisecond)
	editTx(t, b, buffer.Tx{Actor: human, Base: head(b), Group: buffer.GroupJoin}, ins(1, "-"))

	if _, err := h.Undo(human); err != nil || text(b) != initial {
		t.Fatalf("human Undo: %v, text %q", err, text(b))
	}
	if res, err := h.UndoTurn(turn); err != nil || len(res.Conflicts) > 0 || text(b) != "xfoo\n" {
		t.Fatalf("UndoTurn: %+v %v, text %q", res, err, text(b))
	}
	if _, err := h.Undo(human); err != nil || text(b) != initial {
		undo, _ := h.Groups(human)
		t.Fatalf("human Undo after agent deletion undone: err=%v, text %q, want %q (human undo stack %+v)", err, text(b), initial, undo)
	}
}

// TestDC5R5PartialDeleteOfLatestEntryRetiresGroup (BIG, Q5):
// Turn T has two entries ("ONE " and "TWO "); the agent never edits again.
// The human deletes exactly "TWO " (the group's latest entry). UndoTurn
// deletes "ONE " (res.Applied is non-empty, so kept = res.Applied.IsEmpty() &&
// w.done is false) and retires g. When the human undoes its deletion, "TWO "
// comes back with no group able to undo it.
func TestDC5R5PartialDeleteOfLatestEntryRetiresGroup(t *testing.T) {
	const initial = "alpha\nbeta\ngamma\n"
	b, h, _ := setup(initial)
	defer h.Close()

	turn := b.BeginTurn(agent)
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(0, "ONE "))
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(len(text(b)), "TWO\n"))
	b.EndTurn(turn)

	// Human deletes exactly "TWO\n" (the group's latest entry).
	i := strings.Index(text(b), "TWO\n")
	edit(t, b, human, del(i, i+len("TWO\n")))

	// UndoTurn undoes "ONE " and retires the group.
	if res, err := h.UndoTurn(turn); err != nil || len(res.Conflicts) > 0 || text(b) != initial {
		t.Fatalf("first UndoTurn: %+v %v, text %q", res, err, text(b))
	}
	// Human undoes its deletion: "TWO\n" comes back.
	if res, err := h.Undo(human); err != nil || len(res.Conflicts) > 0 || !strings.HasSuffix(text(b), "TWO\n") {
		t.Fatalf("human Undo: %+v %v, text %q", res, err, text(b))
	}

	got, err := dc5r5UndoUntilNothing(b, 6, func() (buffer.Result, error) { return h.UndoTurn(turn) })
	if err != nil && !errors.Is(err, ErrNothing) {
		t.Fatalf("UndoTurn after human undo: %v", err)
	}
	if got != initial {
		undo, _ := h.Groups(agent)
		t.Fatalf("UndoTurn returned ErrNothing with latest entry \"TWO\\n\" stranded: %q, want %q (agent undo stack %+v)", got, initial, undo)
	}
}
