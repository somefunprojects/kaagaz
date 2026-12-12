package workspace_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// TestZZReviewSearchRecheckStaysInRoot: a shown hit is re-checked against
// the file's bytes, but those bytes must come from this worktree. After the
// refresh, a directory of the worktree is replaced by a symlink into a
// sibling worktree of the same repository (or the whole root is replaced by
// the sibling). The walk would never follow that link; Recheck must not
// either, and must not confirm the hit from the sibling's file.
func TestZZReviewSearchRecheckStaysInRoot(t *testing.T) {
	const body = "package sub\n\nfunc Marker() {}\n"
	setup := func(t *testing.T) (main, sib string, s *workspace.Snapshot) {
		tmp := t.TempDir()
		main = filepath.Join(tmp, "main")
		sib = filepath.Join(tmp, "sib")
		fixture.MainRepo(t, main)
		fixture.LinkedWorktree(t, main, sib, "sib")
		fixture.Write(t, main, map[string]string{"sub/a.go": body})
		fixture.Write(t, sib, map[string]string{"sub/a.go": body})
		fixture.Age(t, main)
		_, s = refresh(t, main)
		if _, ok := s.Files["sub/a.go"]; !ok {
			t.Fatalf("sub/a.go not in manifest: %v", s.Paths())
		}
		return main, sib, s
	}
	t.Run("directory swapped for symlink to sibling", func(t *testing.T) {
		main, sib, s := setup(t)
		if err := os.Rename(filepath.Join(main, "sub"), filepath.Join(main, "sub.moved")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(sib, "sub"), filepath.Join(main, "sub")); err != nil {
			t.Fatal(err)
		}
		if c, n := s.Recheck("sub/a.go", 3, "func Marker() {}"); c != workspace.CheckGone {
			t.Errorf("Recheck through a symlink into the sibling worktree = %q line %d; want %q (the bytes are the sibling's)", c, n, workspace.CheckGone)
		}
	})
	t.Run("root replaced by sibling", func(t *testing.T) {
		main, sib, s := setup(t)
		if err := os.Rename(main, main+".moved"); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(sib, main); err != nil {
			t.Fatal(err)
		}
		if c, n := s.Recheck("sub/a.go", 3, "func Marker() {}"); c != workspace.CheckGone {
			t.Errorf("Recheck after the root was replaced by another worktree = %q line %d; want %q (root identity changed)", c, n, workspace.CheckGone)
		}
	})
}
