package workspace

import (
	"path/filepath"
	"strings"
	"testing"
)

// Promise 3 when git cannot say what is tracked (no git on PATH): nothing
// collapses, every file is listed, and one line says why.
func TestZZCollapseWithoutGit(t *testing.T) {
	dir := gitRepo(t)
	put(t, filepath.Join(dir, "a.go"), "package a\n")
	git(t, dir, "add", "a.go")
	many(t, filepath.Join(dir, "gen"), 2100)
	t.Setenv("PATH", t.TempDir())
	w := openWS(t, dir)
	for range 2 {
		s := refreshed(t, w)
		if len(s.Skipped.Collapsed) != 0 || countUnder(s, "gen") != 2100 || !strings.Contains(s.Skipped.Short(), "untracked folders are listed in full") {
			t.Fatalf("collapsed %+v, listed %d, short %q", s.Skipped.Collapsed, countUnder(s, "gen"), s.Skipped.Short())
		}
	}
}
