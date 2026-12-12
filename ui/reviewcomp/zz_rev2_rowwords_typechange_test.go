package reviewcomp

import (
	"context"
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

// BIG: Typechange link -> regular file.
// In review/changeset/content.go:148-153, opacity[Symlink] > opacity[Text], so
// replacing a symlink with a regular text file produces KindMode (120000->100644)
// plus KindReplace with Content==Symlink and Parts[0].New holding the entire
// regular file's bytes. rowWords (ui/reviewcomp/project.go:2475,2500-2501) checks
// only ex.Content==Symlink && len(ex.Parts)==1, so it falsely renders the new
// regular file as "link now -> <entire file contents>" (up to HugeBytes).
func TestZZRev2RowWordsLinkToFile(t *testing.T) {
	root := t.TempDir()
	write := func(rel, s string, m os.FileMode) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, rel), []byte(s), m); err != nil {
			t.Fatal(err)
		}
	}
	write("target.txt", "target\n", 0o644)
	write("file2link.txt", "before\n", 0o644)
	if err := os.Symlink("target.txt", filepath.Join(root, "link2file.txt")); err != nil {
		t.Fatal(err)
	}
	base := gitCommitBase(t, root)

	// file -> link
	if err := os.Remove(filepath.Join(root, "file2link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target.txt", filepath.Join(root, "file2link.txt")); err != nil {
		t.Fatal(err)
	}
	// link -> regular multi-line text file
	if err := os.Remove(filepath.Join(root, "link2file.txt")); err != nil {
		t.Fatal(err)
	}
	write("link2file.txt", "alpha line\nbeta line\ngamma line\n", 0o644)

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
	doc := sess.Doc()
	src := New(&dirBuffers{t: t, root: root, docs: map[string]*view.Document{}})
	t.Cleanup(src.Close)

	for _, more := range []string{claim.More, ""} {
		notes := notesOf(src.Update(doc, Options{ClaimMore: more}))

		// Premise: file -> link still says "link now -> target.txt" and mode change.
		if !slices.Contains(notes["file2link.txt"], "mode 100644 → 120000") ||
			!slices.Contains(notes["file2link.txt"], "link now → target.txt") {
			t.Fatalf("more %q: premise: file2link.txt rows = %q", more, notes["file2link.txt"])
		}

		// Premise: link -> file has its mode change row.
		if !slices.Contains(notes["link2file.txt"], "mode 120000 → 100644") {
			t.Fatalf("more %q: premise: link2file.txt missing mode row: %q", more, notes["link2file.txt"])
		}

		for _, w := range notes["link2file.txt"] {
			for _, raw := range []string{"path=", "mode=", "content=", "from=", "blob="} {
				if strings.Contains(w, raw) {
					t.Errorf("more %q: link2file.txt has raw form %q: %q", more, raw, w)
				}
			}
			if strings.HasPrefix(w, "link now →") {
				t.Errorf("more %q: regular file replacing a symlink falsely says %q", more, w)
			}
			if strings.Contains(w, "alpha line") || strings.Contains(w, "beta line") {
				t.Errorf("more %q: notice row dumps regular file body: %q", more, w)
			}
			if w == "changed, 1 line" {
				t.Errorf("more %q: 3-line regular file replacing a symlink wrongly says %q", more, w)
			}
		}
	}
}
