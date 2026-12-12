package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func runGitUI(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := testgit.Command(dir, args...)
	cmd.Env = testgit.Env("GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func openTestLoop(t *testing.T, root, base, stateDir string) (*Loop, *surface) {
	t.Helper()
	l, err := OpenLoop(LoopOptions{Root: root, Base: base, StateDir: stateDir, Open: "main.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	s := newSurface(t, l.W)
	s.settle()
	return l, s
}

func coldReviewText(t *testing.T, root, base string) string {
	t.Helper()
	l, _ := openTestLoop(t, root, base, filepath.Join(t.TempDir(), "coldstate"))
	defer l.Close()
	return l.W.ReviewText()
}

// TestZZSLWorkspaceReloadMatchesColdAndSleepWake checks:
//  1. Two workspaces in one process stay isolated.
//  2. Reload on one workspace after ref moves, gc, and edits equals a cold
//     open byte-for-byte.
//  3. Sleep/Close drops the memo and Wake/reopen matches cold.
func TestZZSLWorkspaceReloadMatchesColdAndSleepWake(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	mkRepo := func(name string) (root, commit, state string) {
		dir := t.TempDir()
		root = filepath.Join(dir, name)
		files := map[string]string{"main.go": "package main\n"}
		for i := range 5 {
			files["f"+strconv.Itoa(i)+".txt"] = "one " + strconv.Itoa(i) + "\n"
		}
		var err error
		if commit, err = NewScratchWorkspace(root, files); err != nil {
			t.Fatal(err)
		}
		return root, commit, filepath.Join(dir, "state")
	}

	root1, c1, state1 := mkRepo("ws1")
	root2, c2, state2 := mkRepo("ws2")
	os.WriteFile(filepath.Join(root1, "f0.txt"), []byte("changed 0\n"), 0o644)
	os.WriteFile(filepath.Join(root2, "f1.txt"), []byte("other ws\n"), 0o644)

	l1, s1 := openTestLoop(t, root1, c1, state1)
	defer func() {
		if l1 != nil {
			l1.Close()
		}
	}()
	l2, _ := openTestLoop(t, root2, c2, state2)
	defer l2.Close()

	if got, want := l1.W.ReviewText(), coldReviewText(t, root1, c1); got != want {
		t.Fatalf("r1 initial differs from cold:\ngot:\n%s\nwant:\n%s", got, want)
	}
	if got, want := l2.W.ReviewText(), coldReviewText(t, root2, c2); got != want {
		t.Fatalf("r2 initial differs from cold:\ngot:\n%s\nwant:\n%s", got, want)
	}

	// Ref moved, annotated tag added, gc run, working file modified
	runGitUI(t, root1, "branch", "side", c1)
	runGitUI(t, root1, "tag", "-a", "-m", "t1", "tg", c1)
	os.WriteFile(filepath.Join(root1, "f0.txt"), []byte("changed again\n"), 0o644)
	runGitUI(t, root1, "gc", "-q")

	loads := l1.W.rv.loads
	l1.W.Run(s1.h, CmdReviewReload)
	s1.until("the reload", func() bool { return l1.W.rv.loads > loads && !l1.W.Busy() })
	s1.settle()

	if got, want := l1.W.ReviewText(), coldReviewText(t, root1, c1); got != want {
		t.Fatalf("r1 reload after gc/ref differs from cold:\ngot:\n%s\nwant:\n%s", got, want)
	}
	if got, want := l2.W.ReviewText(), coldReviewText(t, root2, c2); got != want {
		t.Fatalf("r2 after r1 reload differs from cold:\ngot:\n%s\nwant:\n%s", got, want)
	}

	// Sleep (Close) and Wake (reopen on same StateDir)
	if err := l1.Close(); err != nil {
		t.Fatal(err)
	}
	l1, s1 = openTestLoop(t, root1, c1, state1)
	_ = s1
	if got, want := l1.W.ReviewText(), coldReviewText(t, root1, c1); got != want {
		t.Fatalf("r1 after sleep/wake differs from cold:\ngot:\n%s\nwant:\n%s", got, want)
	}
}
