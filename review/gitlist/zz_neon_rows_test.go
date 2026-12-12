package gitlist

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Staged deletion followed by recreating the file untracked on disk:
// git status --porcelain=v2 -uall reports both the staged delete and
// the untracked file, but gitlist drops the untracked file and shows
// only Deleted (-1, +0), hiding the new working-tree content.
func TestStagedDeleteRecreatedUntrackedShownOnlyAsDeleted(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "old\n")
	commitAll(t, dir)

	git(t, dir, "rm", "-q", "a.txt")
	write(t, dir, "a.txt", "brand new line 1\nbrand new line 2\nbrand new line 3\n")

	status := git(t, dir, "status", "--porcelain=v2", "-z", "--untracked-files=all")
	if !strings.Contains(status, "? a.txt\x00") {
		t.Fatalf("precondition: git status did not list untracked a.txt: %q", status)
	}

	_, res := list(t, dir, Options{})
	r := rowOf(res, "a.txt")
	if r == nil {
		t.Fatalf("a.txt missing from rows: %+v", res.Rows)
	}
	// The file exists on disk with 3 new lines; showing it solely as
	// Deleted with Added==0 hides the new working-tree file completely.
	if r.Status == Deleted && len(res.Rows) == 1 {
		t.Fatalf("a.txt exists on disk with 3 new lines, but gitlist hid the untracked file and reported only %+v", *r)
	}
}

// A tracked file moved & staged at a new path (while its old path stays
// in the index) and replaced on disk by a folder of untracked files:
// git diff -M reports a Rename (not Delete), ls-files --directory hides
// the folder, and assemble's gone map misses OldPath, exploding the
// folder into one row per file.
func TestRenamedFileReplacedByFolderExplodesIntoFileRows(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "keep", strings.Repeat("same content line\n", 30))
	commitAll(t, dir)

	if err := os.Rename(filepath.Join(dir, "keep"), filepath.Join(dir, "moved")); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "moved")
	for i := range 10 {
		write(t, dir, fmt.Sprintf("keep/f%d.txt", i), "u\n")
	}

	_, res := list(t, dir, Options{})
	folder := rowOf(res, "keep/")
	if folder == nil || folder.Status != Untracked || folder.Files != 10 {
		t.Fatalf("want one untracked folder row keep/ with Files=10; got %d rows: %q", len(res.Rows), paths(res))
	}
}

// A file added in HEAD (not present in HEAD~1) is removed on disk (still
// in the index) and replaced by a folder of untracked files. Diffing
// against HEAD~1 produces no diff row for that path, ls-files --directory
// hides the folder, so gitlist emits every file individually instead of
// one folder row.
func TestFileReplacedByFolderAgainstOlderBaseExplodesIntoFileRows(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "other.txt", "1\n")
	commitAll(t, dir)
	write(t, dir, "keep", "2\n")
	commitAll(t, dir)

	if err := os.Remove(filepath.Join(dir, "keep")); err != nil {
		t.Fatal(err)
	}
	for i := range 10 {
		write(t, dir, fmt.Sprintf("keep/f%d.txt", i), "u\n")
	}

	l, err := New(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	res, err := l.List(context.Background(), "HEAD~1")
	if err != nil {
		t.Fatal(err)
	}

	folder := rowOf(res, "keep/")
	if folder == nil || folder.Status != Untracked || folder.Files != 10 {
		t.Fatalf("want one untracked folder row keep/ with Files=10; got %d rows: %q", len(res.Rows), paths(res))
	}
}

// A tracked file replaced on disk by a folder, when the Lister is opened
// at that folder as a sub-root: parseDiff drops the Deleted file because
// it lacks the trailing-slash prefix, ls-files --directory hides the
// folder, and gitlist emits every file individually instead of one row.
func TestFileReplacedByFolderOpenedAtSubrootExplodesIntoFileRows(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "sub/keep", "k\n")
	commitAll(t, dir)

	if err := os.Remove(filepath.Join(dir, "sub", "keep")); err != nil {
		t.Fatal(err)
	}
	for i := range 10 {
		write(t, dir, fmt.Sprintf("sub/keep/f%d.txt", i), "u\n")
	}

	_, res := list(t, filepath.Join(dir, "sub", "keep"), Options{})
	if len(res.Rows) != 1 || res.Rows[0].Path != "sub/keep/" || res.Rows[0].Rel != "./" || res.Rows[0].Files != 10 {
		t.Fatalf("want one folder row sub/keep/ (Rel=./ Files=10); got %d rows: %q", len(res.Rows), paths(res))
	}
}

// When ls-files --unmerged hits MaxOutput (while diff and untracked do
// not), unmerged paths are silently dropped without setting MoreAtLeast,
// because List forgets to check unm.over.
func TestUnmergedOutputCapSilentlyDropsConflictWithoutMoreAtLeast(t *testing.T) {
	dir := newRepo(t)
	for i := range 8 {
		write(t, dir, fmt.Sprintf("c%02d.txt", i), "base\n")
	}
	commitAll(t, dir)
	git(t, dir, "checkout", "-q", "-b", "other")
	for i := range 8 {
		git(t, dir, "rm", "-q", fmt.Sprintf("c%02d.txt", i))
	}
	commitAll(t, dir)
	git(t, dir, "checkout", "-q", "main")
	for i := range 8 {
		write(t, dir, fmt.Sprintf("c%02d.txt", i), "ours\n")
	}
	commitAll(t, dir)
	_ = runIgnore(dir, "merge", "other") // 8 delete/modify conflicts; working tree == HEAD so diff output is empty

	// Each unmerged path emits 2 lines (~120 bytes); 8 paths ~960 bytes.
	// Cap at 350 bytes so only ls-files --unmerged overflows.
	_, res := list(t, dir, Options{MaxOutput: 350})
	if len(res.Rows) >= 8 {
		t.Fatalf("precondition: expected fewer than 8 rows under MaxOutput=350, got %d", len(res.Rows))
	}
	if !res.MoreAtLeast || res.More == 0 {
		t.Fatalf("ls-files --unmerged truncated to %d/8 rows, yet More=%d MoreAtLeast=%v (claim=%q)",
			len(res.Rows), res.More, res.MoreAtLeast, res.Claim())
	}
}
