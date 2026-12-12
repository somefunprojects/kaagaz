package merge3

import (
	"fmt"
	"strings"
	"testing"
)

// Review round 3 (rv/keptnote-r3): merge3.Overwritten edge cases.

func kn3Lines(n int) []string {
	out := make([]string, n)
	for i := range n {
		out[i] = fmt.Sprintf("line %04d\n", i+1)
	}
	return out
}

// BIG (daily): in a file slightly larger than sqrt(maxCells) (2050 lines;
// view/document.go is 2030 lines), diff collapses any change spanning >2048
// lines into one hunk. When a merge cleanly incorporates 100% of the agent's
// changes (either the person edits both ends while the agent edits the middle,
// or the agent edits both ends while the person edits the middle), nothing of
// the agent's is overwritten, yet Overwritten reports a false overwrite.
func TestZZKeptnote3OverwrittenCleanLargeFileHasNoFalseNote(t *testing.T) {
	const n = 2050
	baseL := kn3Lines(n)
	base := strings.Join(baseL, "")

	t.Run("person edits both ends, agent edits middle", func(t *testing.T) {
		theirsL := append([]string(nil), baseL...)
		theirsL[999] = "line 1000 by agent\n"
		theirs := strings.Join(theirsL, "")

		// Person edited line 1 before the merge (clean merge brings in line 1000),
		// then edited line 2050 before saving: agent's line 1000 is untouched.
		oursL := append([]string(nil), baseL...)
		oursL[0] = "line 0001 by person\n"
		edits, _ := Keep(base, strings.Join(oursL, ""), theirs)
		merged := Apply(strings.Join(oursL, ""), edits)
		if !strings.Contains(merged, "line 1000 by agent\n") {
			t.Fatal("premise: merge did not bring in the agent's line 1000")
		}
		savedText := strings.Replace(merged, "line 2050\n", "line 2050 by person\n", 1)
		if got := Overwritten(base, savedText, theirs); len(got) != 0 {
			t.Errorf("Overwritten returned %v, want nil: agent's only change (line 1000) is intact in saved text", got)
		}
	})

	t.Run("agent edits both ends, person edits middle", func(t *testing.T) {
		theirsL := append([]string(nil), baseL...)
		theirsL[0] = "line 0001 by agent\n"
		theirsL[n-1] = "line 2050 by agent\n"
		theirs := strings.Join(theirsL, "")

		oursL := append([]string(nil), baseL...)
		oursL[999] = "line 1000 by person\n"
		edits, _ := Keep(base, strings.Join(oursL, ""), theirs)
		merged := Apply(strings.Join(oursL, ""), edits)
		if !strings.Contains(merged, "line 0001 by agent\n") || !strings.Contains(merged, "line 2050 by agent\n") {
			t.Fatal("premise: merge did not bring in both of the agent's lines")
		}
		if got := Overwritten(base, merged, theirs); len(got) != 0 {
			t.Errorf("Overwritten returned %v, want nil: both agent changes (lines 1 and %d) are intact in merged text", got, n)
		}
	})
}

// SMALL: Overwritten disagrees with Kept even when the agent's deletion does
// NOT survive. Because strict requires h.a0 == c.b0 && h.a1 == c.b0 (a pure
// insertion with no adjacent edit), keeping a line over an agent's deletion
// while also editing a neighboring line (before or after the merge) causes
// Overwritten to return nil.
func TestZZKeptnote3OverwrittenKeptOverDeletionBesideAdjacentEdit(t *testing.T) {
	for _, c := range []struct {
		name               string
		base, ours, theirs string
	}{
		{
			name:   "middle deletion kept plus edit above",
			base:   "one\ntwo\nthree\nfour\n",
			ours:   "x one\nmine two\nthree\nfour\n",
			theirs: "one\nthree\nfour\n",
		},
		{
			name:   "middle deletion kept plus edit below",
			base:   "one\ntwo\nthree\nfour\n",
			ours:   "one\nmine two\nx three\nfour\n",
			theirs: "one\nthree\nfour\n",
		},
		{
			name:   "top-edge deletion kept plus edit on line 2",
			base:   "one\ntwo\nthree\n",
			ours:   "mine one\nx two\nthree\n",
			theirs: "two\nthree\n",
		},
		{
			name:   "bottom-edge deletion kept plus edit on line 2",
			base:   "one\ntwo\nthree\n",
			ours:   "one\nx two\nmine three\n",
			theirs: "one\ntwo\n",
		},
		{
			name:   "straddling deletion with line put back",
			base:   "one\ntwo\nthree\nfour\n",
			ours:   "x one\nmine two\nx three\nfour\n",
			theirs: "one\nthree\nfour\n",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			if k := Kept(c.base, c.ours, c.theirs); len(k) == 0 {
				t.Fatalf("premise: Kept returned nil for %s", c.name)
			}
			if got := Overwritten(c.base, c.ours, c.theirs); len(got) == 0 {
				t.Errorf("Overwritten returned nil, want non-empty: agent's deletion did not survive in ours (%q over %q)", c.ours, c.theirs)
			}
		})
	}
}
