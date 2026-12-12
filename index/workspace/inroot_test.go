package workspace_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// TestReadsStayInRoot: Refresh and Verify refuse a replaced root with
// ErrWorkspaceChanged; Recheck does not enter a directory that became
// another worktree (holds a .git), nor follow an in-root symlink.
func TestReadsStayInRoot(t *testing.T) {
	tmp := t.TempDir()
	main, sib := filepath.Join(tmp, "main"), filepath.Join(tmp, "sib")
	fixture.MainRepo(t, main)
	fixture.LinkedWorktree(t, main, sib, "sib")
	fixture.Write(t, main, map[string]string{"d/a.go": "package d\n", "e/a.go": "package d\n"})
	w, s := refresh(t, main)
	if err := s.Verify(); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Recheck("d/a.go", 1, "package d"); c != workspace.CheckSame {
		t.Fatalf("recheck %q", c)
	}
	fixture.Write(t, main, map[string]string{"d/.git": "gitdir: elsewhere\n"})
	if c, _ := s.Recheck("d/a.go", 1, "package d"); c != workspace.CheckGone {
		t.Errorf("recheck inside a nested worktree = %q", c)
	}
	if err := os.RemoveAll(filepath.Join(main, "e")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("d", filepath.Join(main, "e")); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Recheck("e/a.go", 1, "package d"); c != workspace.CheckGone {
		t.Errorf("recheck through an in-root symlink = %q", c)
	}
	if err := os.Rename(main, main+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(sib, main); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(); !errors.Is(err, workspace.ErrWorkspaceChanged) {
		t.Errorf("verify after replacement: %v", err)
	}
	if _, err := w.Refresh(context.Background()); !errors.Is(err, workspace.ErrWorkspaceChanged) {
		t.Errorf("refresh after replacement: %v", err)
	}
}
