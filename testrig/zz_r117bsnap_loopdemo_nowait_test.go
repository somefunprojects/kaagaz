package testrig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// R117 B piece 1 added "wait idle" to loop-demo between the question's
// save ("expect disk geometry.go ~ @loose") and "agent run 1". Without it
// the scenario fails every time (8 of 8 runs), at frame-is 11-draft, which
// comes after its own "wait idle": the text of the frame is the same, but
// the review's overview lane (ticks and scroll thumb in the last column)
// sits one row off. Before R117 B the scenario passed without the line.
//
// The settled picture should not depend on whether the save's review
// reload (now an AutoBase load, with git subprocesses) finished before the
// agent wrote NOTES.md: a person who answers a question while a reload runs
// sees the lane off by a row until something else rebuilds it. This plays
// loop-demo exactly as committed, minus that one line.
func TestZZR117bsnapLoopDemoWithoutAddedWaitIdle(t *testing.T) {
	path := filepath.Join("..", "testdata", "scenarios", "loop-demo.txt")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const added = "expect disk geometry.go ~ @loose\nwait idle\n\n# answered\n"
	text := string(data)
	if strings.Count(text, added) != 1 {
		t.Fatalf("loop-demo no longer has the added line in place:\n%q", added)
	}
	text = strings.Replace(text, added, "expect disk geometry.go ~ @loose\n\n# answered\n", 1)
	sc, err := ParseText(path, text)
	if err != nil {
		t.Fatal(err)
	}
	RunScenario(t, sc, Options{})
}
