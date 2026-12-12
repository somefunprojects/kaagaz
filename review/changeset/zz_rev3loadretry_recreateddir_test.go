package changeset

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A folder removed while git listed (producing WorkUnreadable with ENOENT or
// ENOTDIR) can be recreated by the concurrent writer before unreadableDir's
// Lstat runs. Lstat then returns nil and unreadableDir marks it
// TypeUnreadable ("directory: no such file or directory") instead of
// TypeScanChanged (Torn) — the exact mechanism seen in
// TestZZEnoentConcurrentWriterEnds.
func TestZZRev3LoadRetryRecreatedDirNotUnreadable(t *testing.T) {
	for _, tc := range []struct {
		name   string
		detail string
	}{
		{"enoent", "no such file or directory"},
		{"enotdir", "not a directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := retryTree(t)
			recreated := filepath.Join(dir, "sub", "deeper")
			if err := os.MkdirAll(recreated, 0o755); err != nil {
				t.Fatal(err)
			}
			g := addRow{testGit, WorkRow{Path: "sub/deeper/", Status: WorkUnreadable, Detail: tc.detail}}
			cs, err := Load(context.Background(), dir, "HEAD", "", Options{Git: g})
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			_, tm := cs.Manifests()
			e, ok := tm.Entries["sub/deeper/"]
			if !ok {
				t.Fatalf("missing entry for sub/deeper/")
			}
			if e.Type != TypeScanChanged || !cs.Torn {
				t.Errorf("sub/deeper/: got %+v (torn=%v); want TypeScanChanged and Torn=true, not TypeUnreadable", e, cs.Torn)
			}
		})
	}
}
