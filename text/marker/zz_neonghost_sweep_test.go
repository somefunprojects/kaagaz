package marker

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
)

// TestNeonGhostSweepMoveSelfRestoreOrder checks that RestampSteps matches
// step-by-step Mark.Through when a move-line step self-restores a touched
// marker past another marker's end, followed by further edits.
func TestNeonGhostSweepMoveSelfRestoreOrder(t *testing.T) {
	// Text: "aa\nbb\ncc\n" (9 bytes).
	// m0 on "aa" [0, 2), m1 on "bb" [3, 5).
	// Step 1 (rev 1): moveLineUp on "bb": delete [0, 3) ("aa\n"), insert "aa\n" at 6;
	// self-restore Entry 1 [0, 3) -> At 3.
	// Step 2 (rev 2): insert "XX" at 2 ("bbXX\naa\ncc\n").
	cs1, err := change.New(9,
		change.Replace{Start: 0, End: 3},
		change.Replace{Start: 6, End: 6, Text: "aa\n"},
	)
	if err != nil {
		t.Fatal(err)
	}
	cs2, err := change.New(9, change.Replace{Start: 2, End: 2, Text: "XX"})
	if err != nil {
		t.Fatal(err)
	}
	steps := []Step{
		{Rev: 1, Changes: cs1, Restores: []Restore{{Entry: 1, From: 0, To: 3, At: 3}}},
		{Rev: 2, Changes: cs2},
	}

	var s Set
	s, m0, err := s.Add(Spec{Start: 0, End: 2, Layer: 1, Stick: NeverGrows, OnDelete: Collapse}, 0)
	if err != nil {
		t.Fatal(err)
	}
	s, m1, err := s.Add(Spec{Start: 3, End: 5, Layer: 1, Stick: NeverGrows, OnDelete: Collapse}, 0)
	if err != nil {
		t.Fatal(err)
	}

	got := s.RestampSteps(uint64(len(steps)), func(i uint64) Step { return steps[i] })

	for _, orig := range []Mark{m0, m1} {
		want := orig
		for _, st := range steps {
			want = want.Through(st)
		}
		_, g, ok := got.Stamp(orig.ID)
		if !ok {
			t.Fatalf("marker %d missing after RestampSteps", orig.ID)
		}
		if g.Start != want.Start || g.End != want.End || g.Deleted != want.Deleted {
			t.Errorf("marker %d: RestampSteps gave [%d,%d) del=%v, want [%d,%d) del=%v",
				orig.ID, g.Start, g.End, g.Deleted, want.Start, want.End, want.Deleted)
		}
	}
}
