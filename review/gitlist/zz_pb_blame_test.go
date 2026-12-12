package gitlist

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestZZPBBlameAmendRenameMergeAndGitFailure(t *testing.T) {
	dir := makeBlameRepo(t)
	p := filepath.Join(dir, "old.go")
	if err := os.WriteFile(p, []byte("package a\n\nfunc base() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitBlameTest(t, dir, nil, "add", "old.go")
	runGitBlameTest(t, dir, []string{
		"GIT_AUTHOR_NAME=Orig Author",
		"GIT_AUTHOR_DATE=1700000000 +0000",
		"GIT_COMMITTER_DATE=1700000000 +0000",
	}, "commit", "-q", "-m", "orig commit")

	// Rename old.go -> new.go and commit with a different author.
	runGitBlameTest(t, dir, nil, "mv", "old.go", "new.go")
	runGitBlameTest(t, dir, []string{
		"GIT_AUTHOR_NAME=Renamer",
		"GIT_AUTHOR_DATE=1700010000 +0000",
		"GIT_COMMITTER_DATE=1700010000 +0000",
	}, "commit", "-q", "-m", "rename file")

	// Branch side adds a line, main adds another, merge them.
	runGitBlameTest(t, dir, nil, "checkout", "-q", "-b", "side")
	if err := os.WriteFile(filepath.Join(dir, "new.go"), []byte("package a\n\nfunc base() {}\nfunc side() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitBlameTest(t, dir, []string{
		"GIT_AUTHOR_NAME=Side Dev",
		"GIT_AUTHOR_DATE=1700020000 +0000",
		"GIT_COMMITTER_DATE=1700020000 +0000",
	}, "commit", "-q", "-am", "side func")

	runGitBlameTest(t, dir, nil, "checkout", "-q", "main")
	if err := os.WriteFile(filepath.Join(dir, "other.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitBlameTest(t, dir, nil, "add", "other.go")
	runGitBlameTest(t, dir, []string{
		"GIT_AUTHOR_NAME=Main Dev",
		"GIT_AUTHOR_DATE=1700030000 +0000",
		"GIT_COMMITTER_DATE=1700030000 +0000",
	}, "commit", "-q", "-m", "main other")
	runGitBlameTest(t, dir, []string{
		"GIT_AUTHOR_NAME=Merger",
		"GIT_AUTHOR_DATE=1700040000 +0000",
		"GIT_COMMITTER_DATE=1700040000 +0000",
	}, "merge", "--no-ff", "-q", "-m", "merge side", "side")

	l, err := New(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	// Rename + merge attribution: line 0/2 = Orig Author, line 3 = Side Dev.
	b, err := l.Blame(context.Background(), "", "new.go", DefaultBlameMaxBytes, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := b.Commits[b.Lines[2]].Author; got != "Orig Author" {
		t.Fatalf("renamed line 2 author = %q, want Orig Author", got)
	}
	if got := b.Commits[b.Lines[3]].Author; got != "Side Dev" {
		t.Fatalf("merged line 3 author = %q, want Side Dev", got)
	}

	// Commit --amend changes HEAD commit author/summary without changing new.go's blobID:
	// BlameIfChanged must NOT treat it as Unchanged.
	runGitBlameTest(t, dir, nil, "checkout", "-q", "side")
	runGitBlameTest(t, dir, []string{
		"GIT_AUTHOR_NAME=Amended Side",
		"GIT_AUTHOR_DATE=1700050000 +0000",
		"GIT_COMMITTER_DATE=1700050000 +0000",
	}, "commit", "--amend", "--reset-author", "-q", "-m", "amended side")
	b2, err := l.BlameIfChanged(context.Background(), "", "new.go", DefaultBlameMaxBytes, false, b.Head, b.BlobID)
	if err != nil {
		t.Fatal(err)
	}
	if b2.Unchanged {
		t.Fatal("BlameIfChanged returned Unchanged after HEAD moved via commit --amend")
	}
	if got := b2.Commits[b2.Lines[3]].Author; got != "Amended Side" {
		t.Fatalf("amended author = %q, want Amended Side", got)
	}

	// Git failing: non-existent git binary returns error cleanly without panic.
	badGit := filepath.Join(t.TempDir(), "missing-git")
	if _, err := New(context.Background(), dir, Options{Git: badGit}); err == nil {
		t.Fatal("expected error for missing git binary")
	}
}
