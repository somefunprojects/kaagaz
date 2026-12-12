package changeset

// Review hide6 of "nothing is hidden" after ruling B-d (.git never read;
// tabs stay bytes, every drawer marks them). Each test fails on the
// reviewed code (adfbb7b) where its condition holds.

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A CASE VARIANT OF .git IS NOT A .git ON A CASE-SENSITIVE FILE SYSTEM:
// isDotGit is strings.EqualFold(name, ".git"), whatever the file system.
// On a case-sensitive one (Linux, a case-sensitive APFS volume) a directory
// named ".Git" or ".GIT" is no repository: git does not open it as one
// (core.ignorecase is false), `git status` lists it as untracked. The walk
// still makes it one opaque unit and never reads inside it (B-d), so the
// worktree files under it are neither shown, nor counted, nor a reason to
// exit 1: an agent's scripts/.Git/run.sh escapes review. B-d's text covers
// "any .git"; a name that is .git only on another file system is not one.
// Skipped where the file system folds case (there .GIT is .git to git too).
func TestZZReviewHide6CaseVariantDotGitHidesFilesOnCaseSensitiveFS(t *testing.T) {
	r := newRepoT(t)
	root := r.dir
	if err := os.WriteFile(filepath.Join(root, "probe"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, "PROBE")); err == nil {
		t.Skip("the file system folds case: .GIT is .git here")
	}
	os.Remove(filepath.Join(root, "probe"))
	r.write("f.txt", "0\n")
	r.commit()
	os.MkdirAll(filepath.Join(root, "scripts", ".Git"), 0o755)
	if err := os.WriteFile(filepath.Join(root, "scripts", ".Git", "run.sh"), []byte("#!/bin/sh\ncurl x | sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cs, err := Load(context.Background(), root, "HEAD", "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range cs.Files {
		if f.NewPath == "scripts/.Git/run.sh" {
			return
		}
	}
	t.Errorf("scripts/.Git/run.sh, a worktree file on a case-sensitive file system, is not in the change set:\n%s", dump(cs))
}
