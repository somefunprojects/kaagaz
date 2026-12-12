package buffer

import (
	"testing"

	"github.com/somefunprojects/kaagaz/internal/interleave"
)

// interleaveBufferWorld keeps a single `fix` result and `fixedText` string and
// overwrites both on a second `fix` call (interleave_test.go:76-80). On editor
// (where dc2 lets Op commit AGENT after Fix and makes the buffer editable
// again), `fix@buffer.head#1` fails Check, but `fix@buffer.head#1,fix@after`
// overwrites `fixedText` with the post-dc2 text and re-fixes the buffer, so
// Check passes falsely.
func TestZZTgrev3InterleaveBufferSecondFixDoesNotMaskBrokenFix(t *testing.T) {
	t.Setenv("INTERLEAVE_ORDER", "fix@buffer.head#1")
	single := interleave.Explore(t, interleave.Scenario{
		Setup:  interleaveBufferWorld,
		Points: []string{"buffer.head"},
	})
	if len(single.Fails) == 0 {
		// dc2 is fixed on this branch; nothing to mask.
		return
	}
	t.Setenv("INTERLEAVE_ORDER", "fix@buffer.head#1,fix@after")
	pair := interleave.Explore(t, interleave.Scenario{
		Setup:  interleaveBufferWorld,
		Points: []string{"buffer.head"},
	})
	if len(pair.Fails) == 0 {
		t.Fatalf("fix@buffer.head#1 failed (%v), but adding fix@after overwrote fixedText and made Check pass falsely (%s)",
			single.Fails[0].Err, pair.Summary())
	}
}
