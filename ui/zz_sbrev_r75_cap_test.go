package ui

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func sbrevShortSubtestsCap(t *testing.T, testName string) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.short", "-test.v", "-test.count=1", "-test.run=^"+testName+"$")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s -short failed: %v\n%s", testName, err, out)
	}
	prefix := "=== RUN   " + testName + "/"
	var subs []string
	for _, line := range strings.Split(string(out), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), prefix); ok {
			subs = append(subs, rest)
		}
	}
	return subs
}

// Under -short, TestR75LinesAroundTheCap must reach all 13 state axis values
// and must exercise "unsaved" and "changed on disk while pending" past the
// 64-file cap (n >= 65 with first=false), where z.go becomes a read-only copy.
func TestZZSBRevR75LinesAroundTheCapShortCoverage(t *testing.T) {
	if testing.Short() {
		t.Skip("re-runs a cut suite in a subprocess: full tier only (machinery lead, round 2)")
	}
	subs := sbrevShortSubtestsCap(t, "TestR75LinesAroundTheCap")
	wantStates := []string{
		"saved",
		"saved, the index's",
		"unsaved",
		"unsaved, undone while pending",
		"unsaved, undone after",
		"unsaved, saved while pending",
		"unsaved, saved after",
		"unsaved, edited and saved after",
		"changed on disk while pending",
		"changed on disk after",
		"merged after",
		"unsaved, merged after",
		"edited after, undone",
	}
	seenState := map[string]bool{}
	pastCap := map[string]bool{}
	for _, sub := range subs {
		parts := strings.Split(sub, "/")
		if len(parts) != 3 {
			continue
		}
		st, files, first := parts[0], parts[1], parts[2]
		seenState[st] = true
		if (files == "65_files" || files == "66_files") && first == "first=false" {
			pastCap[st] = true
		}
	}
	var missing []string
	for _, st := range wantStates {
		if !seenState[strings.ReplaceAll(st, " ", "_")] {
			missing = append(missing, st)
		}
	}
	if len(missing) > 0 {
		t.Errorf("TestR75LinesAroundTheCap -short drops state axis values: %v (ran: %v)", missing, subs)
	}
	for _, st := range []string{"unsaved", "changed on disk while pending"} {
		if !pastCap[strings.ReplaceAll(st, " ", "_")] {
			t.Errorf("TestR75LinesAroundTheCap -short never tests %q past the 64-file cap (65/66 files with first=false)", st)
		}
	}
}
