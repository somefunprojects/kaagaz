package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Replacing a tour of the same title after a stop's lines were deleted on
// disk must bind to the new tour's lines (which showTour just validated)
// and hash them, not reuse the previous tour's Deleted excerpt.
func TestZZNeonTours2ReplaceAfterDeleteRebindsAndHashes(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	x.s.size = port.Point{X: 1100, Y: 6000}
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "c line 2", "c line 7", "d line 4")

	c := filepath.Join(x.root, "pkg", "c.go")
	old, err := os.ReadFile(c)
	if err != nil {
		t.Fatal(err)
	}
	// Delete stop 1's lines on disk; lines 2-3 are now c line 4 and c line 5.
	after := strings.Replace(string(old), "c line 2\nc line 3\n", "", 1)
	writeTourFile(t, c, after)
	x.waitMB(t, "changed · was:")

	// Hand over a new tour with the same title pointing at the new pkg/c.go:2-3.
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	d := x.waitMB(t, "d line 4")
	if strings.Contains(d, "changed · was:") {
		t.Fatalf("replaced tour reused the previous tour's deleted excerpt instead of rebinding pkg/c.go:2-3:\n%s", d)
	}
	if !strings.Contains(d, "c line 4") || !strings.Contains(d, "c line 5") {
		t.Fatalf("replaced tour stop 1 does not show current lines 2-3 (c line 4..5):\n%s", d)
	}
	p := x.l.W.listResults()
	if !p.stops[0].has {
		t.Fatalf("replaced tour stop 1 was never hashed:\n%s", d)
	}
}

// Replacing a tour of the same title after lines were inserted above a stop
// on disk must bind and hash the new tour's lines 2-3, not keep watching
// the old tour's shifted lines 4-5.
func TestZZNeonTours2ReplaceAfterShiftHashesNewLines(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	x.s.size = port.Point{X: 1100, Y: 6000}
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "2\tc line 2", "c line 7", "d line 4")

	c := filepath.Join(x.root, "pkg", "c.go")
	old, err := os.ReadFile(c)
	if err != nil {
		t.Fatal(err)
	}
	shifted := "added 1\nadded 2\n" + string(old)
	writeTourFile(t, c, shifted)
	x.waitMB(t, "4\tc line 2")

	// Hand over a new tour of the same title: pkg/c.go:2-3 is now "added 2\nc line 1".
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	d := x.waitMB(t, "d line 4")
	if !strings.Contains(d, "added 2") {
		t.Fatalf("replaced tour kept old shifted stop (lines 4-5) instead of binding new lines 2-3:\n%s", d)
	}
	// Editing the new line 2 ("added 2") must mark stop 1.
	writeTourFile(t, c, strings.Replace(shifted, "added 2\n", "added TWO\n", 1))
	x.waitMarks(t, map[string]bool{row1: true, row2: false, row3: false}, "added TWO")
}
