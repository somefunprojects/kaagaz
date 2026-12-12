package ui

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func sbrevShortSubtestsR801(t *testing.T, testName string) []string {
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

// Under -short, TestR801AttackOffCodeThenKeyThenWords must run every off-code
// press (including "item head", "mark lane", and "inside edge") with at least
// one comment key so the refusal + typed-words-in-no-file check runs for each
// press (CmdMarkReviewed returns early without checking comment refusal or
// typing words).
func TestZZSBRevR801OffCodePressesTestedWithCommentKey(t *testing.T) {
	if testing.Short() {
		t.Skip("re-runs a cut suite in a subprocess: full tier only (machinery lead, round 2)")
	}
	subs := sbrevShortSubtestsR801(t, "TestR801AttackOffCodeThenKeyThenWords")
	wantPresses := []string{
		"notice",
		"lane",
		"file",
		"item head",
		"More",
		"mark",
		"mark file",
		"mark lane",
		"empty space",
		"pane title",
		"lane strip",
		"inside edge",
		"removed row",
		"multibuffer head",
	}
	withCommentKey := map[string]bool{}
	for _, sub := range subs {
		parts := strings.Split(sub, "/")
		if len(parts) != 3 {
			continue
		}
		press, key := parts[0], parts[1]
		if key == CmdComment || key == CmdCommentBox || key == CmdCommentEdit {
			withCommentKey[press] = true
		}
	}
	var missing []string
	for _, p := range wantPresses {
		if !withCommentKey[strings.ReplaceAll(p, " ", "_")] {
			missing = append(missing, p)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("TestR801AttackOffCodeThenKeyThenWords -short never tests comment key + typing after presses: %v (ran: %v)", missing, subs)
	}
}
