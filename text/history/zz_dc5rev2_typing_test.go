package history

import (
	"testing"
	"time"
)

// TestDC5Rev2RefusedUndoSplitsTyping: Q2. The human types "ab"; the agent
// glues "Q" to it, so the human's Undo is refused (a conflict, nothing
// undone). revert seals the human's open group anyway. The agent takes
// its "Q" back and the human goes on typing "c" right after "ab", quickly:
// before the seal "c" joined "ab" (one group, as typing always does), now
// it starts a group of its own, so one Undo takes out "c" only. A refused
// undo changed nothing, so it should not change how the next keystroke
// groups. Promise: one Undo takes out the whole run of typing "abc".
func TestDC5Rev2RefusedUndoSplitsTyping(t *testing.T) {
	const initial = "x\n"
	b, h, c := setup(initial)
	defer h.Close()
	edit(t, b, human, ins(1, "a"))
	c.tick(100 * time.Millisecond)
	edit(t, b, human, ins(2, "b"))
	if undo, _ := h.Groups(human); len(undo) != 1 {
		t.Fatalf("setup: \"ab\" should be one group, got %+v", undo)
	}

	edit(t, b, agent, ins(3, "Q")) // "xabQ": glued to the human's word
	if res, err := h.Undo(human); err != nil || len(res.Conflicts) == 0 {
		t.Fatalf("setup: human Undo should be refused: res %+v err %v, text %q", res, err, text(b))
	}
	if _, err := h.Undo(agent); err != nil {
		t.Fatalf("agent Undo: %v", err)
	}
	if got := text(b); got != "xab\n" {
		t.Fatalf("setup: text %q", got)
	}

	c.tick(100 * time.Millisecond)
	edit(t, b, human, ins(3, "c"))
	if undo, _ := h.Groups(human); len(undo) != 1 {
		t.Errorf("\"c\" typed right after \"ab\" did not join its group: human undo stack %+v", undo)
	}
	if _, err := h.Undo(human); err != nil {
		t.Fatalf("Undo: %v", err)
	}
	if got := text(b); got != initial {
		t.Fatalf("one Undo after typing \"abc\": text %q, want %q", got, initial)
	}
}
