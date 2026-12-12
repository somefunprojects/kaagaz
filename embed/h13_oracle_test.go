package embed

import (
	"strings"
	"testing"
)

// TestH13OracleRuleH checks the model's (H) oracle itself (manager rulings
// (a) and (a'), 2026-11-26/27): a discarded word in a buffer and on no disk
// fails unless the buffer took it in from a ghost that was said (the note,
// or an earlier question about that landing).
func TestH13OracleRuleH(t *testing.T) {
	discarded := map[string]bool{"// t10": true}
	buf := "package x\n// t10\n"
	ghost := "package x\n// t10\n"
	later := "package x\n// t11\n"

	// no ghost note and no earlier ghost question: the word came back by
	// no said path
	took := map[string]bool{}
	h13NoteGhost(buf, ghost, false, discarded, took)
	if err := h13RuleH("b.go", buf, later, discarded, took); err == nil {
		t.Fatal("(H) passed a discarded word in the buffer, on no disk, with no ghost note")
	}

	// taken in under the note, then the disk moved on (seed 182): exempt
	took = map[string]bool{}
	h13NoteGhost(buf, ghost, true, discarded, took)
	if err := h13RuleH("b.go", buf, later, discarded, took); err != nil {
		t.Fatalf("(H) failed a word taken in under the ghost note: %v", err)
	}

	// the note was said but the disk did not hold the word: not exempt
	took = map[string]bool{}
	h13NoteGhost(buf, later, true, discarded, took)
	if err := h13RuleH("b.go", buf, later, discarded, took); err == nil {
		t.Fatal("(H) exempted a word the ghost bytes did not hold")
	}

	// the buffer dropped the word, then it came back with no note: fails
	took = map[string]bool{"// t10": true}
	h13NoteGhost("package x\n", later, false, discarded, took)
	h13NoteGhost(buf, later, false, discarded, took)
	if err := h13RuleH("b.go", buf, later, discarded, took); err == nil {
		t.Fatal("(H) kept an exemption after the buffer dropped the word")
	}
}

// TestH13Seed182Shrink replays seed 182's shortest failing steps (37): a
// discard-all's reload took in a ghost holding a discarded word, a
// ghost already asked about (no note: the record left the book at the
// question), then a hung write landed over it. Passes under ruling (a').
func TestH13Seed182Shrink(t *testing.T) {
	const steps = "close b.go; close b.go; type b.go; save a.go; reopen b.go; hang b.go; save a.go; dtdiscard b.go; dtsave a.go; disk a.go; land b.go; reload a.go; discard c.go; discardall c.go; discard b.go; reopen a.go; discardall c.go; undiscard a.go; undiscard a.go; save a.go; disk c.go; reload a.go; type c.go; disk c.go; hang c.go; hang c.go; land c.go; type b.go; reload c.go; close c.go; hang b.go; dtdiscard b.go; land b.go; save b.go; discardall b.go; type b.go; land b.go"
	var ops []h13Op
	for _, s := range strings.Split(steps, "; ") {
		k, f, _ := strings.Cut(s, " ")
		ops = append(ops, h13Op{k, f})
	}
	if at, err := h13Play(t, ops); err != nil {
		t.Fatalf("step %d: %v", at, err)
	}
}
