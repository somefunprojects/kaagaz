package workspace_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// Reviewer test (ignore-rules-complete): a real linked worktree
// made by git (its .git is a file; info/exclude and config live in the
// common directory), excludesFile via an include chain, nested negations.
// The search walk's paths and its Ignored count agree with git ls-files
// (--directory counts an ignored directory once).
func TestZZRevWorktreeAgreesWithGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	home := t.TempDir()
	xdg := filepath.Join(home, "xdg")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	os.Unsetenv("GIT_CONFIG_GLOBAL")
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_CONFIG_HOME=" + xdg, "GIT_CONFIG_NOSYSTEM=1", "LC_ALL=C",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t"}
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := testgit.Command(dir, args...)
		cmd.Env = env
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return string(out)
	}
	base := real(t, t.TempDir())
	main := filepath.Join(base, "main")
	os.MkdirAll(main, 0o755)
	git(main, "init", "-q", "-b", "main")
	git(main, "commit", "-q", "--allow-empty", "-m", "x")
	wt := filepath.Join(base, "wt")
	git(main, "worktree", "add", "-q", "-b", "w", wt)
	fixture.Write(t, home, map[string]string{
		".gitconfig": "[include]\n\tpath = conf/a\n",
		"conf/a":     "[core]\n\texcludesFile = ~/gi ; global\n",
		"gi":         "*.log\n",
	})
	fixture.Write(t, filepath.Join(main, ".git"), map[string]string{"info/exclude": "/gen/\n*.bak\n"})
	fixture.Write(t, wt, map[string]string{
		".gitignore":     "build/\n!*.keep.log\n",
		"src/.gitignore": "!x.bak\n*.tmp\n",
		"src/a.go":       "a", "src/x.bak": "b", "src/y.bak": "c", "src/t.tmp": "d", "src/k.keep.log": "e",
		"build/o/p": "f", "gen/g.go": "g", "q.log": "h", "deep/build/z": "i", "deep/z.go": "j",
	})
	_, s := refresh(t, wt)
	var want []string
	for _, p := range strings.Split(git(wt, "ls-files", "-o", "--exclude-standard"), "\n") {
		if p != "" {
			want = append(want, p)
		}
	}
	sort.Strings(want)
	if got := s.Paths(); !reflect.DeepEqual(got, want) {
		t.Errorf("paths\n got %q\nwant %q (git)", got, want)
	}
	ign := strings.Fields(git(wt, "ls-files", "-o", "-i", "--directory", "--exclude-standard"))
	if s.Skipped.Ignored != len(ign) {
		t.Errorf("Skipped.Ignored %d, git lists %d: %q", s.Skipped.Ignored, len(ign), ign)
	}
	for _, p := range []string{"src/y.bak", "gen/g.go", "q.log", "build/o/p", "deep/build/z", "src/t.tmp"} {
		if !s.Ignored(p) {
			t.Errorf("Snapshot.Ignored(%q) = false; git ignores it", p)
		}
	}
}
