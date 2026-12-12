package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// The review header names the base's ref as it is (origin/main, not main)
// and, past two weeks, the base commit's age; a host-given base too.
func TestZZBaseHeaderNameAndAge(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	old := "@" + strconv.FormatInt(time.Now().Add(-125*24*time.Hour).Unix(), 10) + " +0000"
	oldGit := func(args ...string) string {
		t.Helper()
		cmd := testgit.Command(repo, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = append(cmd.Env, "GIT_COMMITTER_DATE="+old, "GIT_AUTHOR_DATE="+old)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	oldGit("init", "-q", "-b", "main")
	uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 1\n")
	oldGit("add", ".")
	oldGit("commit", "-q", "-m", "main-1")
	m1 := oldGit("rev-parse", "HEAD")
	uiMBGit(t, repo, "update-ref", "refs/remotes/origin/main", m1)
	uiMBGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	uiMBGit(t, repo, "switch", "-q", "-c", "feat")
	uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 2\n")
	uiMBGit(t, repo, "commit", "-q", "-am", "feat-1")

	for i, c := range []struct {
		name      string
		base      string
		mergeBase bool
		want      string
	}{
		{"merge base", "", true, "base " + m1[:12] + " · merge base with origin/main · 4 months old"},
		{"host id", m1, false, "base " + m1[:12] + " · 4 months old"},
		{"host ref", "origin/main", false, "base " + m1[:12] + " · origin/main · 4 months old"},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, err := OpenLoop(LoopOptions{
				Root:        repo,
				Base:        c.base,
				MergeBase:   c.mergeBase,
				StateDir:    filepath.Join(dir, "state"+strconv.Itoa(i)),
				Open:        "a.go",
				Font:        testFont(),
				ManualAgent: true,
				Strict:      true,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			s := newSurface(t, l.W)
			s.settle()
			if got := l.W.baseLabel(); got != c.want {
				t.Fatalf("header = %q, want %q", got, c.want)
			}
			if txt := l.W.ReviewText(); !strings.HasPrefix(txt, c.want+" · ") {
				first, _, _ := strings.Cut(txt, "\n")
				t.Fatalf("review text first line = %q, want prefix %q", first, c.want)
			}
		})
	}
}
