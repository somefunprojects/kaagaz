package gocmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestZZHyd2GoTelemetryChild(t *testing.T) {
	home := t.TempDir()
	binDir := t.TempDir()
	fakeGo := filepath.Join(binDir, "go")
	if err := os.WriteFile(fakeGo, []byte("#!/bin/sh\nprintf '%s\\n' \"$GO_TELEMETRY_CHILD\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	baseEnv := append(os.Environ(), "GO_TELEMETRY_CHILD=1")
	out, err := Command(baseEnv, "env", "GOOS").Output()
	if err != nil {
		t.Fatalf("Command(baseEnv): %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != "2" {
		t.Fatalf("GO_TELEMETRY_CHILD with override = %q; want %q", got, "2")
	}

	outNil, err := Command(nil, "version").Output()
	if err != nil {
		t.Fatalf("Command(nil): %v", err)
	}
	if got := strings.TrimSpace(string(outNil)); got != "2" {
		t.Fatalf("GO_TELEMETRY_CHILD with nil env = %q; want %q", got, "2")
	}
}
