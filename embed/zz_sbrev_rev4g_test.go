package embed

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func sbrevShortSubtestsRev4g(t *testing.T, testName string) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.short", "-test.v", "-test.count=1", "-test.run=^"+testName+"$")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s -short failed: %v\n%s", testName, err, out)
	}
	prefix := "=== RUN   " + testName + "/cells/"
	var subs []string
	for _, line := range strings.Split(string(out), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), prefix); ok {
			subs = append(subs, rest)
		}
	}
	return subs
}

// Under -short, TestZZRev4gMatrix must match real ev12Surface values ("file pane",
// "multibuffer", "review code", "review removed") rather than mismatched literals
// ("file", "review_code", "removed") that silently drop 23 of 29 shortKeep entries,
// and must cover every surface, gesture, event, non-default root (including
// ev12Removed), 320 px sample, and byte shape (including an invisible-letter
// shape on review code so the g84Copy refusal branch is not dead code).
func TestZZSBRevRev4gMatrixShortCoverage(t *testing.T) {
	if testing.Short() {
		t.Skip("re-runs a cut suite in a subprocess: full tier only (machinery lead, round 2)")
	}
	subs := sbrevShortSubtestsRev4g(t, "TestZZRev4gMatrix")
	norm := func(s string) string { return strings.ReplaceAll(s, " ", "_") }
	reviewNorm := norm(string(ev12Review))
	removedNorm := norm(string(ev12Removed))

	seenSurface := map[string]bool{}
	seenGesture := map[string]bool{}
	seenEvent := map[string]bool{}
	seenRoot := map[string]bool{}
	seenBytes := map[string]bool{}
	seen320 := false
	reviewInvisible := false
	removedRoot := false

	for _, sub := range subs {
		parts := strings.Split(sub, "/")
		switch parts[0] {
		case "gesture":
			if len(parts) == 3 {
				seenSurface[parts[1]] = true
				seenGesture[parts[2]] = true
			}
		case "event":
			if len(parts) == 4 {
				seenSurface[parts[2]] = true
				seenEvent[parts[3]] = true
			}
		case "root":
			if len(parts) == 4 {
				seenRoot[parts[1]] = true
				seenSurface[parts[2]] = true
				if parts[2] == removedNorm {
					removedRoot = true
				}
			}
		case "320_px":
			if len(parts) == 3 {
				seen320 = true
				seenSurface[parts[1]] = true
			}
		case "bytes":
			if len(parts) == 3 {
				seenBytes[parts[1]] = true
				seenSurface[parts[2]] = true
				if parts[2] == reviewNorm && (parts[1] == "zero-width_joiner" || parts[1] == "no-break_space") {
					reviewInvisible = true
				}
			}
		}
	}

	for _, s := range ev12Surfaces {
		if !seenSurface[norm(string(s))] {
			t.Errorf("TestZZRev4gMatrix -short drops surface %q (total cells run: %d: %v)", s, len(subs), subs)
		}
	}
	var missingGestures []string
	for _, g := range r4Gestures() {
		if !seenGesture[norm(g.name)] {
			missingGestures = append(missingGestures, g.name)
		}
	}
	if len(missingGestures) > 0 {
		t.Errorf("TestZZRev4gMatrix -short drops gestures: %v", missingGestures)
	}
	var missingEvents []string
	for _, ev := range r4Events() {
		if !seenEvent[norm(ev.name)] {
			missingEvents = append(missingEvents, ev.name)
		}
	}
	if len(missingEvents) > 0 {
		t.Errorf("TestZZRev4gMatrix -short drops %d of %d r4Events: %v", len(missingEvents), len(r4Events()), missingEvents)
	}
	var missingRoots []string
	for _, r := range r4Roots()[1:] {
		if !seenRoot[norm(r.name)] {
			missingRoots = append(missingRoots, r.name)
		}
	}
	if len(missingRoots) > 0 {
		t.Errorf("TestZZRev4gMatrix -short drops non-default roots: %v", missingRoots)
	}
	if !removedRoot {
		t.Errorf("TestZZRev4gMatrix -short never runs %q on any non-default root", ev12Removed)
	}
	if !seen320 {
		t.Errorf("TestZZRev4gMatrix -short runs zero 320 px cells in r4MatrixSample")
	}
	wantBytes := []string{"emoji", "zero-width joiner", "no-break space", "right to left", "combining accent", "a long line"}
	var missingBytes []string
	for _, b := range wantBytes {
		if !seenBytes[norm(b)] {
			missingBytes = append(missingBytes, b)
		}
	}
	if len(missingBytes) > 0 {
		t.Errorf("TestZZRev4gMatrix -short drops r4MatrixSample byte shapes: %v", missingBytes)
	}
	if !reviewInvisible {
		t.Errorf("TestZZRev4gMatrix -short never runs zero-width joiner or no-break space on %q (g84Copy refusal branch is dead)", ev12Review)
	}
}
