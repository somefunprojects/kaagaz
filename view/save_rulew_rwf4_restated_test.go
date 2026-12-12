package view

import (
	"strings"
	"testing"
)

// Restates the two zz_rwf4_secondmerge tests (final review,
// cherry-picked unedited): their premise, "a second clash-free merge
// brings its change in", no longer holds by design (the front's final
// ruling, 2026-12-04): a reopen merge that clashes commits nothing, so the
// next one, measured against the same base, clashes again. The promise
// they guard stands: the save never writes over the line of theirs the
// person was never shown.

// TestZZRWF4SecondMergeAfterAClashMovesBaseAndTheSaveIsUnasked, restated.
func TestRuleWRestatedRWF4SecondMergeAfterAClashStillClashes(t *testing.T) {
	d, _, _, p, old := reopenTab(t, "ONE\ntwo\n")
	reopenLook(t, d, true)
	const theirs2 = "ONE\ntwo\nthree\n"
	writeAside(t, p, theirs2)
	reopenLook(t, d, false)
	if txt := r39Text(d); strings.Contains(txt, "ONE") || strings.Contains(txt, "three") {
		t.Fatalf("a reopen merge after a clash committed text: %q", txt)
	}
	if b, _, _ := reopenBase(d); !sameBase(b, old) {
		t.Fatalf("a reopen merge after a clash moved base: %+v", b)
	}
	// Option B (2026-12-04): cmd-S #1 asks with Overwrite (never writes
	// unasked); cmd-S #2 answers Overwrite for the newly read theirs2.
	if asked, why := reopenSave(d); !asked || !strings.Contains(why, "Overwrite") || readFile(t, p) != theirs2 {
		t.Fatalf("cmd-S #1: asked %v %q, file %q", asked, why, readFile(t, p))
	}
	if asked, why := reopenSave(d); asked || readFile(t, p) != "MINE one\ntwo\n" {
		t.Fatalf("cmd-S #2 (Overwrite): asked %v %q, file %q", asked, why, readFile(t, p))
	}
}

// TestZZRWF4SecondMergeEndsTheStandingOverwriteQuestion, restated.
func TestRuleWRestatedRWF4SecondMergeKeepsTheQuestion(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	const theirs2 = "ONE\ntwo\nthree\n"
	writeAside(t, p, theirs2)
	reopenLook(t, d, false)
	if strings.Contains(r39Text(d), "three") {
		t.Fatalf("the second merge committed: %q", r39Text(d))
	}
	if asked, why := reopenSave(d); !asked || readFile(t, p) != theirs2 {
		t.Fatalf("cmd-S after the second change: asked %v %q, file %q", asked, why, readFile(t, p))
	}
}
