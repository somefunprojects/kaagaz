package reviewcomp

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// changedBannerText returns the "changed since last viewed" banner text on s
// (kept for byte-identical zz_r117bsnap2_banner_test.go).
func changedBannerText(s *Snapshot) string {
	for i := 0; i < s.Len(); i++ {
		h := s.Item(i).Head
		if h == nil || h.Kind != view.HeadBanner {
			continue
		}
		for _, c := range h.Cells {
			if c.Action == ActDismiss {
				return h.Cells[0].Text
			}
		}
	}
	return ""
}

// TestPatchReloadItemOfReturnsCurrentDocItem checks that Snapshot.ItemOf
// returns the current Doc's *reviewdoc.Item pointer even when PatchReload
// reuses an unchanged segment from a previous reload.
func TestPatchReloadItemOfReturnsCurrentDocItem(t *testing.T) {
	root := t.TempDir()
	write := func(rel, s string) {
		p := filepath.Join(root, rel)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.go", "package a\n\nfunc A() int { return 1 }\n")
	baseID := gitCommitBase(t, root)
	write("a.go", "package a\n\nfunc A() int { return 2 }\n")

	load := func() *ledger.Ledger {
		cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
		if err != nil {
			t.Fatal(err)
		}
		l, err := ledger.Build(gounits.Split(cs))
		if err != nil {
			t.Fatal(err)
		}
		return l
	}

	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), load(), reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	bufs := &lazyMemBuffers{
		t:     t,
		texts: map[string]string{"a.go": "package a\n\nfunc A() int { return 2 }\n", "b.go": "package a\n\nfunc B() int { return 1 }\n"},
		docs:  map[string]*view.Document{},
	}
	t.Cleanup(func() {
		for _, vd := range bufs.docs {
			vd.Close()
		}
	})
	src := New(bufs)
	t.Cleanup(src.Close)
	prev := sess.Doc()
	src.Update(prev, Options{})

	write("b.go", "package a\n\nfunc B() int { return 1 }\n")
	if err := sess.Reload(load()); err != nil {
		t.Fatal(err)
	}
	if _, ok := src.PatchReload(Options{}, PlanReload(prev, sess.Doc())); !ok {
		t.Fatalf("PatchReload refused: %q", src.Refusal())
	}
	snap := src.Current()
	for _, it := range snap.Doc.Items {
		if hid, ok := snap.Head(it.Content); ok {
			if got := snap.ItemOf(hid); got != it {
				t.Errorf("ItemOf(head %v) = %p, want current Doc's item %p", hid, got, it)
			}
		}
		for _, tid := range snap.Texts(it.Content) {
			if got := snap.ItemOf(tid); got != it {
				t.Errorf("ItemOf(text %v) = %p, want current Doc's item %p", tid, got, it)
			}
		}
	}
}
