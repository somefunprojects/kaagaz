package gitlist

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func runGitBlameTest(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := testgit.Command(dir, args...)
	cmd.Env = testgit.Env(env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func makeBlameRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGitBlameTest(t, dir, nil, "init", "-q", "-b", "main")
	runGitBlameTest(t, dir, nil, "config", "user.name", "Alice Author")
	runGitBlameTest(t, dir, nil, "config", "user.email", "alice@example.com")
	return dir
}

func TestBlameIncrementalCommitsAndCache(t *testing.T) {
	dir := makeBlameRepo(t)
	p := filepath.Join(dir, "a.go")
	if err := os.WriteFile(p, []byte("package a\n\nfunc one() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitBlameTest(t, dir, nil, "add", "a.go")
	runGitBlameTest(t, dir, []string{
		"GIT_AUTHOR_NAME=Alice Author",
		"GIT_AUTHOR_DATE=1700000000 +0000",
		"GIT_COMMITTER_DATE=1700000000 +0000",
	}, "commit", "-q", "-m", "initial commit")

	if err := os.WriteFile(p, []byte("package a\n\nfunc one() {}\nfunc two() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitBlameTest(t, dir, []string{
		"GIT_AUTHOR_NAME=Bob Builder",
		"GIT_AUTHOR_DATE=1700086400 +0000",
		"GIT_COMMITTER_DATE=1700086400 +0000",
	}, "commit", "-q", "-am", "add func two")

	var blameCalls atomic.Int32
	l, err := New(context.Background(), dir, Options{
		started: func(what string, _ int) {
			if what == "git blame" {
				blameCalls.Add(1)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	b, err := l.Blame(context.Background(), "", "a.go", DefaultBlameMaxBytes, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Lines) != 4 {
		t.Fatalf("got %d lines, want 4", len(b.Lines))
	}
	c0 := b.Commits[b.Lines[0]]
	c3 := b.Commits[b.Lines[3]]
	if c0.Author != "Alice Author" || c0.Summary != "initial commit" || c0.AuthorTime != 1700000000 {
		t.Fatalf("line 0 commit = %+v", c0)
	}
	if c3.Author != "Bob Builder" || c3.Summary != "add func two" || c3.AuthorTime != 1700086400 {
		t.Fatalf("line 3 commit = %+v", c3)
	}
	if string(b.HeadText) != "package a\n\nfunc one() {}\nfunc two() {}\n" {
		t.Fatalf("HeadText = %q", b.HeadText)
	}
	if blameCalls.Load() != 1 {
		t.Fatalf("blame calls = %d, want 1", blameCalls.Load())
	}

	// Same HEAD + blob: BlameIfChanged returns Unchanged without running git blame.
	b2, err := l.BlameIfChanged(context.Background(), "", "a.go", DefaultBlameMaxBytes, false, b.Head, b.BlobID)
	if err != nil {
		t.Fatal(err)
	}
	if !b2.Unchanged || b2.Head != b.Head || b2.BlobID != b.BlobID {
		t.Fatalf("expected Unchanged, got %+v", b2)
	}
	if blameCalls.Load() != 1 {
		t.Fatalf("blame ran again on unchanged HEAD: calls=%d", blameCalls.Load())
	}
}

func TestBlameNeighbours(t *testing.T) {
	// 1. Unborn repo -> NotInHead
	dir := makeBlameRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "new.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := New(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if b, err := l.Blame(context.Background(), "", "new.go", DefaultBlameMaxBytes, false); err != nil || !b.NotInHead {
		t.Fatalf("unborn repo: b=%+v err=%v", b, err)
	}

	// Commit a file with spaces, a normal file, a binary file, and a big file.
	if err := os.WriteFile(filepath.Join(dir, "my file.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin.dat"), []byte{0, 1, 2, 3, 4}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte(strings.Repeat("x\n", 1024)), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitBlameTest(t, dir, nil, "add", "my file.go", "bin.dat", "big.txt")
	runGitBlameTest(t, dir, nil, "commit", "-q", "-m", "commit files")

	// 2. Untracked file -> NotInHead
	if b, err := l.Blame(context.Background(), "", "new.go", DefaultBlameMaxBytes, false); err != nil || !b.NotInHead {
		t.Fatalf("untracked file: b=%+v err=%v", b, err)
	}
	// 3. File with spaces -> works
	if b, err := l.Blame(context.Background(), "", "my file.go", DefaultBlameMaxBytes, false); err != nil || len(b.Lines) != 1 || b.Commits[b.Lines[0]].Summary != "commit files" {
		t.Fatalf("file with spaces: b=%+v err=%v", b, err)
	}
	// 4. Over size bound -> TooBig
	if b, err := l.Blame(context.Background(), "", "big.txt", 100, false); err != nil || !b.TooBig {
		t.Fatalf("big file: b=%+v err=%v", b, err)
	}
	// 5. Binary file (when wantText) -> Binary
	if b, err := l.Blame(context.Background(), "", "bin.dat", DefaultBlameMaxBytes, true); err != nil || !b.Binary {
		t.Fatalf("binary file: b=%+v err=%v", b, err)
	}

	// 6. Detached HEAD -> still works
	head := runGitBlameTest(t, dir, nil, "rev-parse", "HEAD")
	runGitBlameTest(t, dir, nil, "checkout", "-q", "--detach", head)
	if b, err := l.Blame(context.Background(), "", "my file.go", DefaultBlameMaxBytes, false); err != nil || b.Head != head || len(b.Lines) != 1 {
		t.Fatalf("detached HEAD: b=%+v err=%v", b, err)
	}

	// 7. Rebase in progress (stopped on conflict) -> still blames HEAD cleanly
	runGitBlameTest(t, dir, nil, "checkout", "-q", "main")
	if err := os.WriteFile(filepath.Join(dir, "r.txt"), []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitBlameTest(t, dir, nil, "add", "r.txt")
	runGitBlameTest(t, dir, nil, "commit", "-q", "-m", "base r")

	runGitBlameTest(t, dir, nil, "checkout", "-q", "-b", "feat")
	if err := os.WriteFile(filepath.Join(dir, "r.txt"), []byte("line1-feat\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitBlameTest(t, dir, nil, "commit", "-q", "-am", "feat edit")

	runGitBlameTest(t, dir, nil, "checkout", "-q", "main")
	if err := os.WriteFile(filepath.Join(dir, "r.txt"), []byte("line1-main\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitBlameTest(t, dir, nil, "commit", "-q", "-am", "main edit")

	runGitBlameTest(t, dir, nil, "checkout", "-q", "feat")
	cmd := testgit.Command(dir, "rebase", "main")
	if err := cmd.Run(); err == nil {
		t.Fatal("expected rebase conflict")
	}
	b, err := l.Blame(context.Background(), "", "r.txt", DefaultBlameMaxBytes, true)
	if err != nil {
		t.Fatalf("rebase in progress blame error: %v", err)
	}
	if len(b.Lines) != 2 || b.Commits[b.Lines[0]].Summary != "main edit" || b.Commits[b.Lines[1]].Summary != "base r" {
		t.Fatalf("rebase in progress blame = %+v", b)
	}
}
