package reviewcomp

import (
	"context"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// SMALL: rowWords (ui/reviewcomp/project.go:2510) checks ex.Path != it.NewPath
// for KindHunk. On a deleted file, it.NewPath is "" while ex.Path == it.OldPath,
// so under More ("") its own hunk says "changed lines of <path>" instead of
// "changed lines" (unlike added/modified files and BehindMore, which uses itemPath).
func TestZZRev2RowWordsDeletedHunkMore(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "d3.txt"), []byte("a\nb\nc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	base := gitCommitBase(t, root)
	if err := os.Remove(filepath.Join(root, "d3.txt")); err != nil {
		t.Fatal(err)
	}
	cs, err := changeset.Load(context.Background(), root, base, "", changeset.Options{Git: diskGit})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	src := New(&dirBuffers{t: t, root: root, docs: map[string]*view.Document{}})
	t.Cleanup(src.Close)

	notes := notesOf(src.Update(sess.Doc(), Options{ClaimMore: ""}))
	if slices.Contains(notes["d3.txt"], "changed lines of d3.txt") {
		t.Errorf("deleted file's own hunk under More says \"changed lines of d3.txt\" instead of \"changed lines\": %q", notes["d3.txt"])
	}
	if !slices.Contains(notes["d3.txt"], "changed lines") {
		t.Errorf("deleted file's own hunk under More missing \"changed lines\": %q", notes["d3.txt"])
	}
}

// SMALL: `git rm --cached` on a regular tracked file whose bytes match base
// produces KindSpecial with Detail "no longer tracked: ..." (fromgit.go:1104).
// rowWords (ui/reviewcomp/project.go:2489) prefixes every KindSpecial with
// "not a file or link", falsely telling the reviewer a regular file is not a
// file or link.
func TestZZRev2RowWordsGitRmCachedNotSpecialType(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "kept.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	base := gitCommitBase(t, root)
	cmd := testgit.Command(root, "rm", "--cached", "-q", "kept.txt")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git rm --cached: %v\n%s", err, out)
	}
	cs, err := changeset.Load(context.Background(), root, base, "", changeset.Options{Git: diskGit})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	src := New(&dirBuffers{t: t, root: root, docs: map[string]*view.Document{}})
	t.Cleanup(src.Close)

	notes := notesOf(src.Update(sess.Doc(), Options{ClaimMore: claim.More}))
	if len(notes["kept.txt"]) == 0 {
		t.Fatal("premise: kept.txt has no notice rows")
	}
	for _, w := range notes["kept.txt"] {
		if strings.Contains(w, "not a file or link") {
			t.Errorf("regular file unstaged via git rm --cached falsely says \"not a file or link\": %q", w)
		}
	}
}
