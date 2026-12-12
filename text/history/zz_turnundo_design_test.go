package history

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// TestZZTurnUndoDesignUntrimmedNoopConflicts (fails on editor):
// A net-empty replacement turn leaves an untrimmed no-op replacement in inv
// (text/change/algebra.go:96, text/history/undo.go:433). Any later foreign
// edit to those bytes makes carry report a phantom conflict. Under D1/D3/D5
// (no retire), every undone replacement or delete-then-undo hits this unless
// inv is trimmed against a forward net.
func TestZZTurnUndoDesignUntrimmedNoopConflicts(t *testing.T) {
	b, h, _ := setup("alpha\n")
	defer h.Close()

	turn := b.BeginTurn(agent)
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, change.Replace{Start: 0, End: 5, Text: "ALPHA"})
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, change.Replace{Start: 0, End: 5, Text: "alpha"})
	b.EndTurn(turn)

	edit(t, b, human, change.Replace{Start: 0, End: 5, Text: "beta"})

	res, err := h.UndoTurn(turn)
	if err != nil {
		t.Fatalf("UndoTurn: %v", err)
	}
	if len(res.Conflicts) > 0 {
		t.Fatalf("net-empty replacement turn reported phantom conflict after human edit: %+v", res.Conflicts)
	}
}

// TestZZTurnUndoDesignConflictSplitByOwnEntry (fails on editor):
// D1+D2 walk splits foreign runs at each own entry (text/history/undo.go:428).
// A human edit overlapping T's first entry, followed by a second entry of T,
// followed by the human undoing their edit, leaves a permanent phantom
// conflict in pend stranding both of T's edits (same shape as
// TestDC5Rev2RefusedUndoTurnLeavesTurnBehindLaterGroup without seal).
func TestZZTurnUndoDesignConflictSplitByOwnEntry(t *testing.T) {
	const initial = "alpha\nbeta\n"
	b, h, _ := setup(initial)
	defer h.Close()

	turn := b.BeginTurn(agent)
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(0, "ONE "))
	edit(t, b, human, ins(1, "X")) // "OXNE alpha\nbeta\n"
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(len(text(b)), "TWO\n"))
	if res, err := h.Undo(human); err != nil || len(res.Conflicts) > 0 {
		t.Fatalf("human Undo: %+v %v", res, err)
	}
	if got := text(b); got != "ONE alpha\nbeta\nTWO\n" {
		t.Fatalf("setup: got %q", got)
	}

	res, err := h.UndoTurn(turn)
	if err != nil {
		t.Fatalf("UndoTurn: %v", err)
	}
	if len(res.Conflicts) > 0 || text(b) != initial {
		t.Fatalf("UndoTurn failed after human edit was undone: conflicts=%d text=%q want=%q", len(res.Conflicts), text(b), initial)
	}
}

// TestZZTurnUndoDesignHandRetypeVsNet (fails on editor):
// Demonstrates two conflicting readings of D2+D4. Without an intervening own
// entry, carry uses snap.Net(1, 3), which cancels human delete + hand-retype
// (no restore claim) and lets UndoTurn delete the human's hand-typed "foo".
// With an unrelated own entry on another line, carry(1, 2) marks "foo" done
// and rev 4 has no claim, so UndoTurn keeps "foo".
func TestZZTurnUndoDesignHandRetypeVsNet(t *testing.T) {
	b, h, c := setup("x\n")
	defer h.Close()

	turn := b.BeginTurn(agent)
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(1, "foo"))
	edit(t, b, human, del(1, 4))
	c.tick(time.Second)
	edit(t, b, human, ins(1, "foo")) // hand-typed, no restore claim
	if e, ok := b.Snapshot().Entry(head(b)); !ok || len(e.Restores) != 0 {
		t.Fatalf("setup: expected no Restores on hand-typed edit, got %+v", e.Restores)
	}

	if res, err := h.UndoTurn(turn); err != nil || len(res.Conflicts) > 0 {
		t.Fatalf("UndoTurn: %+v %v", res, err)
	}
	// D4 promises: without a claim, hand-retyped "foo" belongs to the human.
	if got := text(b); got != "xfoo\n" {
		t.Fatalf("UndoTurn deleted human's hand-retyped text without restore claim: got %q, want %q", got, "xfoo\n")
	}
}

// TestZZTurnUndoDesignMultiEntryDoneClaimOverwritesHuman (passes on editor):
// Verifies the log entries and Restore claim behind the D4 multi-entry
// replacement counterexample: T replaces "hello"->"WORLD" (rev 1); H1
// replaces "WO"->"XX" (rev 2); H2 replaces "XXRLD"->"hello" (rev 3); T adds
// "Z\n" (rev 4). Net(1, 3) equals rev 1's inverse ([0,5)->"hello"), so carry
// marks rev 1 done. Undoing H2 (rev 5) commits with a full claim
// Restores:[{Entry:3 From:0 To:5 At:0}] restoring "XXRLD" (containing human
// H1's "XX"). Reviving rev 1's inverse on that claim would overwrite H1's "XX".
func TestZZTurnUndoDesignMultiEntryDoneClaimOverwritesHuman(t *testing.T) {
	b, h, c := setup("hello\n")
	defer h.Close()

	turn := b.BeginTurn(agent)
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, change.Replace{Start: 0, End: 5, Text: "WORLD"})
	edit(t, b, human, change.Replace{Start: 0, End: 2, Text: "XX"})
	c.tick(time.Second)
	edit(t, b, human, change.Replace{Start: 0, End: 5, Text: "hello"})
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(len(text(b)), "Z\n"))

	net, err := b.Snapshot().Net(1, 3)
	if err != nil {
		t.Fatal(err)
	}
	e1, _ := b.Snapshot().Entry(1)
	if net.String() != e1.Inverse.String() {
		t.Fatalf("expected Net(1,3) == rev1.Inverse; net=%s inv=%s", net, e1.Inverse)
	}

	if res, err := h.Undo(human); err != nil || len(res.Conflicts) > 0 {
		t.Fatalf("Undo H2: %+v %v", res, err)
	}
	if got := text(b); got != "XXRLD\nZ\n" {
		t.Fatalf("got %q, want %q", got, "XXRLD\nZ\n")
	}
	e5, _ := b.Snapshot().Entry(5)
	if len(e5.Restores) != 1 || e5.Restores[0].Entry != 3 || e5.Restores[0].From != 0 || e5.Restores[0].To != 5 || e5.Restores[0].At != 0 {
		t.Fatalf("expected full claim for rev 3 [0,5)@0, got %+v", e5.Restores)
	}
}
