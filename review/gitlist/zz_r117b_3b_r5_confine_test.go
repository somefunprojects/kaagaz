package gitlist

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// R117 B 3b r5, R2 (confinement): a reading through a symlinked folder
// inside the top that points outside it ("link/locked/", link -> a folder
// next to the top) is neither absolute nor "..", so it is disk-checked;
// diskguard.Lstat follows the symlinked parent, the locked folder outside
// confirms it, and it becomes a row below the top. The disk check is the
// one the list makes (parse.go: lockedDir(l.top + "/" + d)). git never
// walks a symlink, so such a warning can only come from a crafted name.
func TestZZR117b3bR5SymlinkParentNotConfirmed(t *testing.T) {
	root := t.TempDir()
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	top, outside := filepath.Join(root, "top"), filepath.Join(root, "outside")
	locked := filepath.Join(outside, "locked")
	for _, d := range []string{top, locked} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(top, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o755)
	if _, err := os.ReadDir(locked); err == nil {
		t.Skip("the folder is readable anyway (running as root?)")
	}
	stderr := []byte(r4head + "link/locked/': Permission denied\n")
	var throughLink []string
	out, _ := unreadableDirsOn(stderr, func(d string) bool {
		ok := lockedDir(top + "/" + strings.TrimSuffix(d, "/"))
		if ok {
			throughLink = append(throughLink, d)
		}
		return ok
	})
	if len(throughLink) > 0 {
		t.Errorf("a disk check through a symlinked folder confirmed a folder outside the top: %q", throughLink)
	}
	if _, ok := out["link/locked/"]; ok {
		t.Errorf("a folder outside the top (through link) is an unreadable row below it: %q", out)
	}
}
