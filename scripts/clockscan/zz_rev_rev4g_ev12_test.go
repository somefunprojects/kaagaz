package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestZZRev4gEv12RigDoesNotForceEmbedIntoSerial verifies that the ev12 test rig's
// hang guard does not make scripts/clockscan classify ordinary ev12 tests (such
// as TestZZRev4gMatrix, TestEv12ReachFilePane, and ~133 siblings totaling ~580 s
// of sequential weight) as wall-clock assertions. If clockscan flags them,
// scripts/check fast fails and scripts/land's clockscan -add moves ~74% of embed
// out of its 6 parallel shards into the single unsharded -timeout 10m serial run.
func TestZZRev4gEv12RigDoesNotForceEmbedIntoSerial(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(t.TempDir(), "empty")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	_ = run([]string{"-root", root, "-serial", empty, "-baseline", empty}, &out)

	// Pure functional ev12-rig tests that must remain sharded, never wall-clock serial tests.
	mustStaySharded := []string{
		"TestZZRev4gMatrix",
		"TestEv12ReachFilePane",
		"TestEv12ReachMultibuffer",
	}
	var bad []string
	for _, line := range strings.Split(out.String(), "\n") {
		for _, name := range mustStaySharded {
			if strings.Contains(line, " "+name+" in embed asserts on wall-clock time") {
				bad = append(bad, line)
			}
		}
	}
	if len(bad) > 0 {
		t.Fatalf("ev12 rig made clockscan classify functional ev12 tests as wall-clock assertions:\n%s",
			strings.Join(bad, "\n"))
	}
}
