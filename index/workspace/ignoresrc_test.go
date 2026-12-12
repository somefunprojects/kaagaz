package workspace_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// TestIgnoreSourcesOutsideTree: the search walk ignores what git ignores
// from info/exclude and the user's core.excludesFile, not only the tree's
// .gitignore files, and counts it; a negation in the tree re-includes; a
// change to the excludes file is seen at the next refresh. HOME and
// XDG_CONFIG_HOME are fake: the real user's files are never read.
func TestIgnoreSourcesOutsideTree(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	os.Unsetenv("GIT_CONFIG_GLOBAL")
	main := filepath.Join(t.TempDir(), "main")
	fixture.MainRepo(t, main)
	fixture.Write(t, main, map[string]string{
		".git/config":       "[core]\n\trepositoryformatversion = 0\n\tignorecase = true\n",
		".git/info/exclude": "/secret.go\nscratch/\n",
		".gitignore":        "!keep.tmp\n",
		"a.go":              "package a\n",
		"secret.go":         "package a\n",
		"scratch/s.go":      "package s\n",
		"x.TMP":             "t\n",
		"keep.tmp":          "k\n",
		"Notes.MD":          "n\n",
	})
	fixture.Write(t, home, map[string]string{
		".gitconfig":    "[core]\n\texcludesFile = ~/global-ignore\n",
		"global-ignore": "*.tmp\n",
	})
	w, s := refresh(t, main)
	want := []string{".gitignore", "Notes.MD", "a.go", "keep.tmp"}
	if got := s.Paths(); !reflect.DeepEqual(got, want) {
		t.Fatalf("paths\n got %q\nwant %q", got, want)
	}
	if s.Skipped.Ignored != 3 { // secret.go, scratch/, x.TMP (core.ignorecase)
		t.Errorf("ignored %d, want 3", s.Skipped.Ignored)
	}
	for _, p := range []string{"secret.go", "scratch/s.go", "x.TMP"} {
		if !s.Ignored(p) {
			t.Errorf("Snapshot.Ignored(%q) = false", p)
		}
	}
	if _, err := exec.LookPath("git"); err == nil {
		// git agrees (fixture's repository is enough for ls-files).
		cmd := testgit.Command("", "ls-files", "-o", "--exclude-standard")
		cmd.Dir = main
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "xdg"), "GIT_CONFIG_NOSYSTEM=1"}
		if out, err := cmd.Output(); err == nil && string(out) != ".gitignore\nNotes.MD\na.go\nkeep.tmp\n" {
			t.Errorf("git's untracked, not ignored files:\n%s", out)
		}
	}

	// A changed source is seen by the next refresh.
	fixture.Write(t, home, map[string]string{"global-ignore": "*.MD\n"})
	s, err := w.Refresh(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want = []string{".gitignore", "a.go", "keep.tmp", "x.TMP"}
	if got := s.Paths(); !reflect.DeepEqual(got, want) {
		t.Errorf("after the excludes file changed\n got %q\nwant %q", got, want)
	}
}

// TestFolderReadsNoGitSources: a folder outside git uses no global source.
func TestFolderReadsNoGitSources(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	fixture.Write(t, home, map[string]string{"xdg/git/ignore": "*.go\n"})
	dir := t.TempDir()
	fixture.Write(t, dir, map[string]string{"a.go": "package a\n"})
	ws, err := workspace.OpenFolder(dir, workspace.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	s, err := ws.Refresh(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Paths(); !reflect.DeepEqual(got, []string{"a.go"}) {
		t.Errorf("folder paths %q", got)
	}
}

// TestIgnoreNoteInShort: an ignore source that cannot be read is said in
// Skipped.Short (what search and quick open show), once.
func TestIgnoreNoteInShort(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads anything")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	os.Unsetenv("GIT_CONFIG_GLOBAL")
	main := filepath.Join(t.TempDir(), "main")
	fixture.MainRepo(t, main)
	fixture.Write(t, main, map[string]string{"a.go": "package a\n", ".git/info/exclude": "a.go\n"})
	if err := os.Chmod(filepath.Join(main, ".git", "info", "exclude"), 0); err != nil {
		t.Fatal(err)
	}
	_, s := refresh(t, main)
	if got := s.Skipped.Short(); strings.Count(got, "info/exclude: permission denied") != 1 {
		t.Errorf("Short() = %q, want the unreadable info/exclude said once", got)
	}
	if !reflect.DeepEqual(s.Paths(), []string{"a.go"}) {
		t.Errorf("paths %q: the rule could not be read, so a.go is searched", s.Paths())
	}
}
