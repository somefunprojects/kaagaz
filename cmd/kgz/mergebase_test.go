//go:build darwin || cgo

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

func kgzMBGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := testgit.Command(dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid",
		"-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestStandaloneDefaultMergeBaseAndExplicitBaseFlag(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	kgzMBGit(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n\nvar A = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	kgzMBGit(t, repo, "add", ".")
	kgzMBGit(t, repo, "commit", "-q", "-m", "m1")
	m1 := kgzMBGit(t, repo, "rev-parse", "HEAD")
	kgzMBGit(t, repo, "update-ref", "refs/remotes/origin/main", m1)
	kgzMBGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	kgzMBGit(t, repo, "switch", "-q", "-c", "feat")
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n\nvar A = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	kgzMBGit(t, repo, "commit", "-q", "-am", "feat-1")
	f1 := kgzMBGit(t, repo, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n\nvar A = 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	settle := func(w *ui.Workspace) {
		sf := textsurface.New(w, textsurface.Options{Cols: 140, Rows: 40})
		for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			sf.Frame(time.Now())
			if !w.Busy() && !strings.HasPrefix(w.ReviewText(), "The review document is being built") {
				return
			}
		}
		t.Fatalf("review did not settle:\n%s", w.ReviewText())
	}

	// 1. Standalone with no -base: uses merge base m1 with main.
	l1, err := openReal(filepath.Join(repo, "a.go"), ui.LoopOptions{
		Font:        port.FontSpec{Family: "Go Mono", Size: 14},
		ManualAgent: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	settle(l1.W)
	txt1 := l1.W.ReviewText()
	l1.Close()
	first1, _, _ := strings.Cut(txt1, "\n")
	if !strings.HasPrefix(first1, "base "+m1[:12]+" · merge base with origin/main") {
		t.Fatalf("standalone default base = %q, want merge base %s", first1, m1[:12])
	}

	// 2. Standalone with explicit -base f1: f1 wins byte for byte.
	l2, err := openReal(filepath.Join(repo, "a.go"), ui.LoopOptions{
		Font:        port.FontSpec{Family: "Go Mono", Size: 14},
		ManualAgent: true,
		Base:        f1,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	settle(l2.W)
	txt2 := l2.W.ReviewText()
	l2.Close()
	first2, _, _ := strings.Cut(txt2, "\n")
	if !strings.HasPrefix(first2, "base "+f1[:12]+" · this worktree only") {
		t.Fatalf("standalone -base = %q, want explicit base %s", first2, f1[:12])
	}
}
