package reviewcomp

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// BIG: When a file has both a markable item (e.g. KindMode from chmod +x) and
// an unmarkable item (e.g. content over MaxFileBytes -> Unheld / MarkBlocked),
// ticking the markable item makes fileMark return MarkDone even though the
// file's unmarkable item is NOT ticked (MarkBlocked).
func TestZZNeonFileTickMixedMarkableAndUnmarkableShowsDone(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "big.dat")
	if err := os.WriteFile(p, bytes.Repeat([]byte("a"), 256), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := changeset.Options{HugeBytes: 128, Git: diskGit}
	baseID := gitCommitBase(t, root)
	// Change both content (over MaxFileBytes -> Unheld -> Unmarkable) and mode (markable).
	if err := os.WriteFile(p, bytes.Repeat([]byte("b"), 256), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}
	cs, err := changeset.Load(context.Background(), root, baseID, "", opts)
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(cs)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	doc := sess.Doc()
	var markable, unmarkable *reviewdoc.Item
	for _, it := range doc.Items {
		if it.Header.Title != "big.dat" {
			continue
		}
		if it.Unmarkable == "" {
			markable = it
		} else {
			unmarkable = it
		}
	}
	if markable == nil || unmarkable == nil {
		t.Fatalf("premise: want both a markable and an unmarkable item in big.dat, got items=%d (markable=%v unmarkable=%v)",
			len(doc.Items), markable != nil, unmarkable != nil)
	}
	if err := sess.Mark(markable.Content); err != nil {
		t.Fatal(err)
	}
	src := New(&memBuffers{})
	t.Cleanup(src.Close)
	s := src.Update(sess.Doc(), Options{})
	box := ftFileHeadOf(t, s, "big.dat")
	if box.Mark == view.MarkDone {
		t.Fatalf("file big.dat has an unmarkable item (%q, state=%v) that is NOT ticked, yet its file header box shows MarkDone",
			unmarkable.Unmarkable, unmarkable.State)
	}
}
