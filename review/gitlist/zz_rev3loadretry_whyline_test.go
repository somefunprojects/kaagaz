package gitlist

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// On a modified tracked file lacking read permission (EACCES), git diff prints
// "error: open(\"b.txt\"): Permission denied" followed by "fatal: cannot hash
// b.txt". whyLine prefers any later "fatal:" over an earlier "error:", hiding
// "Permission denied" and surfacing the misleading "fatal: cannot hash b.txt."
// to callers (review load, git file list pane, kgz review).
func TestZZRev3LoadRetryEACCESShowsPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses file permission checks")
	}
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	write(t, dir, "b.txt", "b\n")
	commitAll(t, dir)
	write(t, dir, "b.txt", "b changed\n")
	bp := filepath.Join(dir, "b.txt")
	if err := os.Chmod(bp, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(bp, 0o644) })

	l, err := New(context.Background(), dir, Options{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer l.Close()

	_, err = l.List(context.Background(), "HEAD")
	if err == nil {
		t.Fatal("List succeeded on chmod 000 tracked file; want Failed error")
	}
	if KindOf(err) != Failed {
		t.Fatalf("KindOf(err) = %v (%v); want Failed", KindOf(err), err)
	}
	if !strings.Contains(err.Error(), "Permission denied") {
		t.Errorf("List error = %q; want \"Permission denied\" (not masked by later \"fatal: cannot hash\")", err.Error())
	}
}
