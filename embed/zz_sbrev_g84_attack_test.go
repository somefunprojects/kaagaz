package embed

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func sbrevShortSubtestsG84Attack(t *testing.T, testName string) []string {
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

// Under -short, TestG84AttackBetweenGestureAndDeliver must reach every attack
// operation in g84Ops() (all 22) and must exercise ev12Removed outside "held"
// (at least one composing/entered moment).
func TestZZSBRevG84AttackShortCoverage(t *testing.T) {
	if testing.Short() {
		t.Skip("re-runs a cut suite in a subprocess: full tier only (machinery lead, round 2)")
	}
	subs := sbrevShortSubtestsG84Attack(t, "TestG84AttackBetweenGestureAndDeliver")
	seenOp := map[string]bool{}
	seenMoment := map[string]bool{}
	removedNonHeld := false
	for _, sub := range subs {
		parts := strings.Split(sub, "/")
		if len(parts) != 3 {
			continue
		}
		surf, moment, op := parts[0], parts[1], parts[2]
		seenMoment[moment] = true
		seenOp[op] = true
		if surf == strings.ReplaceAll(string(ev12Removed), " ", "_") && moment != "held" {
			removedNonHeld = true
		}
	}
	var missingOps []string
	for _, op := range g84Ops() {
		if !seenOp[strings.ReplaceAll(op.name, " ", "_")] {
			missingOps = append(missingOps, op.name)
		}
	}
	if len(missingOps) > 0 {
		t.Errorf("TestG84AttackBetweenGestureAndDeliver -short drops %d of %d ops: %v (ran: %v)", len(missingOps), len(g84Ops()), missingOps, subs)
	}
	for _, m := range g84Moments {
		if !seenMoment[strings.ReplaceAll(m, " ", "_")] {
			t.Errorf("TestG84AttackBetweenGestureAndDeliver -short drops moment %q", m)
		}
	}
	if !removedNonHeld {
		t.Errorf("TestG84AttackBetweenGestureAndDeliver -short never attacks %q during box open, typing, or entered", ev12Removed)
	}
}
