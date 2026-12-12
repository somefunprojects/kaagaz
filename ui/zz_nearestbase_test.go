package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// With local main ahead of origin/main by unpushed commits, a branch cut from
// local main is reviewed from local main's merge base, and the header says so.
func TestZZNearestBaseHeader(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	uiMBGit(t, repo, "init", "-q", "-b", "main")
	uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 1\n")
	uiMBGit(t, repo, "add", ".")
	uiMBGit(t, repo, "commit", "-q", "-m", "main-1")
	m1 := uiMBGit(t, repo, "rev-parse", "HEAD")
	uiMBGit(t, repo, "update-ref", "refs/remotes/origin/main", m1)
	uiMBGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	uiMBWrite(t, repo, "b.go", "package p\n\nvar B = 1\n")
	uiMBGit(t, repo, "add", ".")
	uiMBGit(t, repo, "commit", "-q", "-m", "unpushed")
	l := uiMBGit(t, repo, "rev-parse", "HEAD")
	uiMBGit(t, repo, "switch", "-q", "-c", "feat")
	uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 2\n")
	uiMBGit(t, repo, "commit", "-q", "-am", "feat-1")

	lp, err := OpenLoop(LoopOptions{
		Root:        repo,
		MergeBase:   true,
		StateDir:    filepath.Join(dir, "state"),
		Open:        "a.go",
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer lp.Close()
	s := newSurface(t, lp.W)
	s.settle()
	if got, want := lp.W.baseLabel(), "base "+l[:12]+" · merge base with main"; got != want {
		t.Fatalf("header = %q, want %q", got, want)
	}
	if d := lp.W.rv.shown; d == nil || len(d.Items) != 1 || d.Items[0].NewPath != "a.go" {
		t.Fatalf("review should hold only feat's a.go, not the unpushed b.go")
	}
}
