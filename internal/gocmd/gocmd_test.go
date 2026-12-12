package gocmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// go env through Command leaves nothing writing in HOME after it returns.
func TestNoTelemetryChildLeft(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go")
	}
	home := t.TempDir()
	env := append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"))
	if out, err := Command(env, "env", "GOOS").Output(); err != nil || len(out) == 0 {
		t.Fatalf("go env: %q %v", out, err)
	}
	time.Sleep(500 * time.Millisecond) // a child would have made its upload folder by now
	var upload bool
	filepath.WalkDir(home, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() && d.Name() == "upload" {
			upload = true
		}
		return nil
	})
	if upload {
		t.Fatal("a telemetry child wrote its upload folder under HOME after go env returned")
	}
	if !slices.Contains(Command(nil, "version").Env, "GO_TELEMETRY_CHILD=2") {
		t.Fatal("no GO_TELEMETRY_CHILD=2")
	}
}
