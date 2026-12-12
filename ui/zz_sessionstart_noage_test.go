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

// A session-start pin states no age, however old its commit: "session start ·
// 4 months old" would read as the session's age.
func TestZZSessionStartStatesNoAge(t *testing.T) {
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
	uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 2\n")

	l, err := OpenLoop(LoopOptions{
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
	defer l.Close()
	s := newSurface(t, l.W)
	s.settle()
	if got, want := l.W.baseLabel(), "base "+m1[:12]+" · session start"; got != want {
		t.Fatalf("header = %q, want %q", got, want)
	}
	loads := l.W.ReviewLoads()
	l.W.Run(s.h, CmdReviewReload) // the pinned session head, BaseSessionStart
	s.until("reloaded", func() bool { return l.W.ReviewLoads() > loads && !l.W.Busy() })
	s.settle()
	if got, want := l.W.baseLabel(), "base "+m1[:12]+" · session start"; got != want {
		t.Fatalf("header after reload = %q, want %q", got, want)
	}
}
