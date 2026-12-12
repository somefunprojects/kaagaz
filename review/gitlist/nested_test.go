package gitlist

import (
	"os"
	"path/filepath"
	"testing"
)

// nestedRepo makes dir/rel a repository of its own with n files in it.
func nestedRepo(t *testing.T, dir, rel string, n int) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, p, "init", "-q", "-b", "main", ".")
	for i := 0; i < n; i++ {
		write(t, p, "f"+string(rune('a'+i))+".txt", "x\n")
	}
}

// A folder with its own repository is one row, flagged Nested, with no
// files counted inside: at the top, inside an untracked folder, under a
// root below the top, and as a linked worktree (a ".git" file). A ".git"
// file that names no repository is not one: git walks that folder.
func TestNestedRepoIsOneRow(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "src/a.go", "package a\n")
	commitAll(t, dir)

	nestedRepo(t, dir, "vendor/inner", 5) // vendor/ holds only a repository
	nestedRepo(t, dir, "top", 7)          // a repository at the top
	write(t, dir, "mixed/one.txt", "1\n")
	nestedRepo(t, dir, "mixed/deep", 3) // a folder with a file and a repository
	nestedRepo(t, dir, "src/sub", 4)    // under a tracked folder: its own row

	// A linked worktree of another repository: its .git is a file.
	other := t.TempDir()
	git(t, other, "init", "-q", "-b", "main", ".")
	write(t, other, "w.txt", "w\n")
	git(t, other, "add", "-A")
	git(t, other, "commit", "-q", "-m", "c")
	git(t, other, "worktree", "add", "-q", filepath.Join(dir, "wt"), "-b", "side")

	// A .git file naming nothing: not a repository by git's test.
	write(t, dir, "fake/.git", "gitdir: /nonexistent/x\n")
	write(t, dir, "fake/f.txt", "f\n")

	_, res := list(t, dir, Options{})
	want := map[string]struct {
		nested       bool
		files, repos int
	}{
		"top/":     {nested: true},
		"src/sub/": {nested: true},
		"wt/":      {nested: true},
		"vendor/":  {repos: 1},
		"mixed/":   {files: 1, repos: 1},
		"fake/":    {files: 1}, // f.txt; git never lists a ".git" name
	}
	for p, w := range want {
		r := rowOf(res, p)
		if r == nil {
			t.Errorf("%s: no row; rows %v", p, rowPaths(res))
			continue
		}
		if r.Nested != w.nested || r.Files != w.files || r.NestedRepos != w.repos || r.Status != Untracked || !r.IsDir() {
			t.Errorf("%s: nested %v files %d repos %d status %v; want %+v", p, r.Nested, r.Files, r.NestedRepos, r.Status, w)
		}
	}
	for _, r := range res.Rows {
		if _, ok := want[r.Path]; !ok {
			t.Errorf("unexpected row %q", r.Path)
		}
	}

	// Root below the top: only what is inside it, the same way.
	_, sub := list(t, filepath.Join(dir, "src"), Options{})
	r := rowOf(sub, "src/sub/")
	if r == nil || !r.Nested || r.Files != 0 || r.Rel != "sub/" {
		t.Fatalf("root src: %+v; rows %v", r, rowPaths(sub))
	}
	if len(sub.Rows) != 1 {
		t.Errorf("root src: rows %v", rowPaths(sub))
	}
}

// A submodule the index knows (a gitlink) stays what it was: an added
// row with mode 160000, not Nested.
func TestGitlinkIsNotNested(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	commitAll(t, dir)
	nestedRepo(t, dir, "mod", 2)
	m := filepath.Join(dir, "mod")
	git(t, m, "add", "-A")
	git(t, m, "commit", "-q", "-m", "c")
	git(t, dir, "add", "mod")
	_, res := list(t, dir, Options{})
	r := rowOf(res, "mod")
	if r == nil || r.Nested || !r.Submodule() || r.Status != Added {
		t.Fatalf("gitlink row %+v; rows %v", r, rowPaths(res))
	}
}

func rowPaths(res *Result) []string {
	var out []string
	for _, r := range res.Rows {
		out = append(out, r.Path)
	}
	return out
}
