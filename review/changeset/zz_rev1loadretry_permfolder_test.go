package changeset

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A real permission-denied folder whose parent lacks execute/search permission
// (mode 0444) makes Lstat fail with EACCES, not ENOENT. unreadableDir must keep
// it TypeUnreadable rather than turning a permission problem into "changed
// during scan" (Torn).
func TestZZRev1LoadRetryUnreadableDirEACCES(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permission checks")
	}
	dir := retryTree(t)
	parent := filepath.Join(dir, "parent")
	locked := filepath.Join(parent, "locked")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })

	g := addRow{testGit, WorkRow{Path: "parent/locked/", Status: WorkUnreadable, Detail: "permission denied"}}
	cs, err := Load(context.Background(), dir, "HEAD", "", Options{Git: g})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	_, tm := cs.Manifests()
	e, ok := tm.Entries["parent/locked/"]
	if !ok {
		t.Fatalf("missing entry for parent/locked/")
	}
	if e.Type != TypeUnreadable || !strings.Contains(e.Detail, "permission denied") {
		t.Errorf("parent/locked/: got %+v (torn=%v); want TypeUnreadable with permission denied, not TypeScanChanged", e, cs.Torn)
	}
	if cs.Torn {
		t.Errorf("cs.Torn = true for a permission-denied folder; want false")
	}
}
