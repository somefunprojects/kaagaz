package embed

import (
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// TestMain gives this package's tests their own socket and lock directory
// (wire/sock.Dir): R49a's locks and the gopls cap (lookup/front) are shared
// by every kaagaz editor of the user, so a test run must neither count
// against nor stop the owner's own gopls.
func TestMain(m *testing.M) {
	testgit.ClearInherited()
	dir, err := os.MkdirTemp("", "h4") // short: socket paths are limited
	if err == nil {
		os.Setenv("XDG_RUNTIME_DIR", dir)
	}
	diskguard.Arm(os.Stderr) // no Frame, Event or host call touches the disk (R102): a run with a hit fails
	code := m.Run()
	if diskguard.Report(os.Stderr) > 0 && code == 0 {
		code = 1
	}
	if err == nil {
		os.RemoveAll(dir)
	}
	os.Exit(code)
}
