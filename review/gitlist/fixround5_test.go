package gitlist

import (
	"os"
	"path/filepath"
	"testing"
)

// (1) A folder spelled otherwise on a case-insensitive disk with
// core.ignorecase false: Dir/a.txt deleted, dir/a.txt there. Every part
// of the path must be in its folder's listing as spelled, so Dir/a.txt is
// deleted, and dir/a.txt (added) is its own row.
func TestFolderCaseWithIgnoreCaseFalse(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "Dir/a.txt", "base\n")
	commitAll(t, dir)
	if _, err := os.Lstat(filepath.Join(dir, "dir", "a.txt")); err != nil {
		t.Skip("case-sensitive file system")
	}
	git(t, dir, "config", "core.ignorecase", "false")
	git(t, dir, "rm", "-q", "--cached", "Dir/a.txt")
	os.Rename(filepath.Join(dir, "Dir"), filepath.Join(dir, "dir"))
	write(t, dir, "dir/a.txt", "another file altogether\nwith other lines\n") // not a rename
	git(t, dir, "add", "dir/a.txt")
	_, res := list(t, dir, Options{})
	if r := rowOf(res, "Dir/a.txt"); r == nil || r.Status != Deleted || r.NoLongerTracked() {
		t.Fatalf("Dir/a.txt: %+v; rows %q", r, paths(res))
	}
	if r := rowOf(res, "dir/a.txt"); r == nil || r.Status == Untracked {
		t.Fatalf("dir/a.txt: %+v", r)
	}
}
