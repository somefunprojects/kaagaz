package index_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// TestZZReviewIso4RegistryCaseMismatch: on a case-insensitive file system
// (APFS default) real git records the worktree path as typed, not as the
// directory lists it: `mkdir wt; git worktree add WT` checks out into the
// existing empty "wt" and writes ".../WT/.git" to the registry. relUnder
// keeps that spelling, so the registry names "WT" while the walk lists "wt"
// and never matches. During the worktree's removal (.git gone first, files
// after, registry still there: the iso3 window) a Refresh takes the dying
// worktree's files as ours, exactly the leak ruling B-c closed. Known as a
// Doubt in DECISIONS.md, but realpath() in workspace.go already respells
// components as listed; relUnder does not use it. Small.
func TestZZReviewIso4RegistryCaseMismatch(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("needs a case-insensitive file system")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	m := filepath.Join(t.TempDir(), "m")
	if err := os.MkdirAll(filepath.Join(m, "wt"), 0o755); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := testgit.Command(m, args...)
		cmd.Env = testgit.Env("GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@a",
			"GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@a", "GIT_CONFIG_NOSYSTEM=1", "HOME="+t.TempDir())
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "i")
	git("worktree", "add", "-q", "WT") // into the existing empty "wt"
	if _, err := os.Stat(filepath.Join(m, "wt", ".git")); err != nil {
		t.Skipf("fixture: case-sensitive file system? %v", err)
	}
	reg, err := os.ReadFile(filepath.Join(m, ".git", "worktrees", "WT", "gitdir"))
	if err != nil || !strings.Contains(string(reg), "/WT/.git") {
		t.Fatalf("fixture: registry %q %v, want the typed spelling WT", reg, err)
	}
	fixture.Write(t, filepath.Join(m, "wt"), map[string]string{"x.go": "package x\n\nfunc Iso4Case() {}\n"})
	fixture.Age(t, m)

	// Removal's first step: .git gone, files and registry entry still there.
	if err := os.Remove(filepath.Join(m, "wt", ".git")); err != nil {
		t.Fatal(err)
	}
	s := snap(t, m)
	r, err := index.Text(context.Background(), s, index.Query{Pattern: "Iso4Case"})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range r.Hits {
		if strings.HasPrefix(h.Path, "wt/") {
			t.Errorf("hit %s:%d from a registered worktree (registry spells it WT); changed=%v notes=%q",
				h.Path, h.Line, r.Changed, r.Notes)
		}
	}
}
