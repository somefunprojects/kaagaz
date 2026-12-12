package testgit

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Reviewer (gitenv): the guard scan checks shell tests only under scripts/
// (relDir == "scripts"). Reviewer attack scripts elsewhere run git on the
// host too: testrig/vm/review/zz_revguest{3,4,5,6}_attack.sh do
//
//	git -C "$R" init -q && git -C "$R" add -A && git -C "$R" ... commit -qm t
//
// without sourcing scripts/internal/gitenv.sh. Under an inherited GIT_DIR
// (git bisect run, a hook), `git -C dir init` re-initialises GIT_DIR's
// repository, not dir, and add/commit then commit the throwaway tree onto
// whatever branch that repository has checked out (replayed on a scratch
// repository: the branch moved and its files were replaced by R's). With
// `--bare` the same `-C dir init` turns that repository's core.bare on.
//
// Promise: every shell test in the repo that runs git on the host (a
// *_test.sh, or a zz_* reviewer script) clears the inherited GIT_* set first.
func TestZZGitenvRevEveryShellTestRunningGitSourcesGitenv(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	var bad []string
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && (skipScanDir(d.Name()) || d.Name() == "notes") {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".sh") {
			return nil
		}
		if !strings.HasSuffix(name, "_test.sh") && !strings.HasPrefix(name, "zz_") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		text := string(b)
		runsGit := false
		for _, line := range strings.Split(text, "\n") {
			tr := strings.TrimSpace(line)
			if tr == "" || strings.HasPrefix(tr, "#") {
				continue
			}
			if gitScriptWord.MatchString(tr) {
				runsGit = true
				break
			}
		}
		if runsGit && !strings.Contains(text, "internal/gitenv.sh") {
			rel, _ := filepath.Rel(root, p)
			bad = append(bad, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) > 0 {
		t.Fatalf("shell tests that run git without sourcing scripts/internal/gitenv.sh (outside the scan's scripts/ scope):\n%s", strings.Join(bad, "\n"))
	}
}
