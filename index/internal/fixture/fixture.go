// Package fixture writes repository trees for the index tests with our own
// writers, not git: .git directories and "gitdir:" files are synthesized
// the way git lays them out.
package fixture

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Write creates every file of files (slash paths relative to dir) with its
// content, making parents.
func Write(t testing.TB, dir string, files map[string]string) {
	t.Helper()
	for p, c := range files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// Age sets the modification time of every file under dir an hour back, so
// the stat key of a file read later is trusted (not "racy").
func Age(t testing.TB, dir string) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	err := filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if fi.Mode().IsRegular() {
			return os.Chtimes(p, old, old)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// MainRepo makes dir a main checkout: dir/.git is a git directory.
func MainRepo(t testing.TB, dir string) {
	t.Helper()
	Write(t, dir, map[string]string{
		".git/HEAD":   "ref: refs/heads/main\n",
		".git/config": "[core]\n\trepositoryformatversion = 0\n",
	})
}

// LinkedWorktree makes wt a linked worktree of the main checkout at main,
// named name: wt/.git is a "gitdir:" file pointing at
// main/.git/worktrees/name, which names its common directory.
func LinkedWorktree(t testing.TB, main, wt, name string) {
	t.Helper()
	gd := filepath.Join(main, ".git", "worktrees", name)
	rel, err := filepath.Rel(wt, gd)
	if err != nil {
		t.Fatal(err)
	}
	Write(t, gd, map[string]string{
		"HEAD":      "ref: refs/heads/" + name + "\n",
		"commondir": "../..\n",
		"gitdir":    filepath.Join(wt, ".git") + "\n",
	})
	Write(t, wt, map[string]string{".git": "gitdir: " + filepath.ToSlash(rel) + "\n"})
}
