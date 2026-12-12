package reviewcomp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

func ffWrite(t *testing.T, root, rel, s string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func ffHeadFolded(s *Snapshot, title string) []bool {
	var out []bool
	for i := 0; i < s.Len(); i++ {
		if h := s.Item(i).Head; h != nil && h.Kind == view.HeadFile {
			if it := s.ItemOf(s.Item(i).ID); it != nil && it.Header.Title == title {
				out = append(out, h.Folded)
			}
		}
	}
	return out
}

// BIG: HeadFile.Folded tracks only the first item of the file's run (fileHeadAt),
// so when item 1 is folded and item 2 is open — or item 2 is unfolded later —
// the file header's chevron says Folded=true (collapsed) while item 2 is open.
func TestZZHydFoldFileChevronTracksOnlyFirstItem(t *testing.T) {
	root := t.TempDir()
	const a0 = "package a\n\nfunc One() int {\n\treturn 1\n}\n\nfunc Two() int {\n\treturn 1\n}\n"
	ffWrite(t, root, "a/a.go", a0)
	baseID := gitCommitBase(t, root)
	a1 := "package a\n\nfunc One() int {\n\treturn 2\n}\n\nfunc Two() int {\n\treturn 2\n}\n"
	ffWrite(t, root, "a/a.go", a1)
	cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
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
	if len(doc.Items) != 2 {
		t.Fatalf("premise: want 2 items in a/a.go, got %d", len(doc.Items))
	}
	bufs := &lazyMemBuffers{t: t, texts: map[string]string{"a/a.go": a1}, docs: map[string]*view.Document{}}
	t.Cleanup(func() {
		for _, vd := range bufs.docs {
			vd.Close()
		}
	})
	src := New(bufs)
	t.Cleanup(src.Close)

	// 1) Item 1 folded, item 2 open: file header chevron must not say Folded=true.
	it1, it2 := doc.Items[0].Content, doc.Items[1].Content
	fold := map[reviewdoc.ContentID]bool{it1: true}
	o := Options{Fold: fold, FoldSig: map[reviewdoc.ContentID][32]byte{}, FoldNotes: map[reviewdoc.ContentID]string{}}
	src.Update(doc, o)
	if hs := ffHeadFolded(src.Current(), "a/a.go"); len(hs) != 1 || hs[0] {
		t.Errorf("item 1 folded and item 2 open: file header Folded = %v, want [false]", hs)
	}

	// 2) Both items folded: the file is not (piece 10: the chevron says
	// the file's own fold, its items' are theirs); the file folded, then
	// item 2 opened via RefoldItems: the chevron stays closed.
	fold[it2] = true
	src.RefoldItems(o, []reviewdoc.ContentID{it2})
	if hs := ffHeadFolded(src.Current(), "a/a.go"); len(hs) != 1 || hs[0] {
		t.Fatalf("both items folded, the file not: file header Folded = %v, want [false]", hs)
	}
	o.FoldFiles = map[string]bool{"a/a.go": true}
	if !src.FoldFile(o, "a/a.go") {
		t.Fatalf("FoldFile refused: %s", src.Refusal())
	}
	delete(fold, it2)
	src.RefoldItems(o, []reviewdoc.ContentID{it2})
	if hs := ffHeadFolded(src.Current(), "a/a.go"); len(hs) != 1 || !hs[0] {
		t.Errorf("the file folded, item 2 opened: file header Folded = %v, want [true]", hs)
	}
}

// BIG: When a folded file spans two runs (or > segItems segments) and a
// patched reload updates only the second run/segment in-place (same +N -M),
// PlanReload reuses the first run's segment with HeadFile.Folded=true while
// the rebuilt second run/segment is open.
func TestZZHydFoldFileChevronAfterPatchedReloadOfSecondRun(t *testing.T) {
	root := t.TempDir()
	const a0 = "package a\n\nfunc One() int {\n\treturn 1\n}\n\nfunc two() int {\n\treturn 1\n}\n"
	const b0 = "package b\n\nfunc B() int {\n\treturn 1\n}\n"
	ffWrite(t, root, "a/a.go", a0)
	ffWrite(t, root, "b/b.go", b0)
	baseID := gitCommitBase(t, root)
	texts := map[string]string{
		"a/a.go": strings.Replace(strings.Replace(a0, "return 1\n}\n\nfunc two", "return 1 //nolint\n}\n\nfunc two", 1), "func two() int {\n\treturn 1", "func two() int {\n\treturn 2", 1),
		"b/b.go": strings.Replace(b0, "return 1", "return 1 //nolint", 1),
	}
	for p, s := range texts {
		ffWrite(t, root, p, s)
	}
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
	doc := sess.Doc()
	var titles []string
	for _, it := range doc.Items {
		titles = append(titles, it.Header.Title)
	}
	if strings.Join(titles, " ") != "a/a.go b/b.go a/a.go" {
		t.Fatalf("premise: a/a.go in two runs around b/b.go: %v", titles)
	}
	bufs := &lazyMemBuffers{t: t, texts: texts, docs: map[string]*view.Document{}}
	t.Cleanup(func() {
		for _, vd := range bufs.docs {
			vd.Close()
		}
	})
	src := New(bufs)
	t.Cleanup(src.Close)
	fold := map[reviewdoc.ContentID]bool{}
	for _, it := range doc.Items {
		if it.Header.Title == "a/a.go" {
			fold[it.Content] = true
		}
	}
	files := map[string]bool{"a/a.go": true} // piece 10: the file's own fold
	o := Options{Fold: fold, FoldSig: map[reviewdoc.ContentID][32]byte{}, FoldNotes: map[reviewdoc.ContentID]string{}, FoldFiles: files}
	src.Update(doc, o)
	if hs := ffHeadFolded(src.Current(), "a/a.go"); !slicesEqual(hs, []bool{true, true}) {
		t.Fatalf("premise: both file heads folded: %v", hs)
	}

	// Agent edits two() in run 2 with the same +N -M so FileLines("a/a.go") is unchanged.
	texts["a/a.go"] = strings.Replace(texts["a/a.go"], "return 2", "return 3", 1)
	ffWrite(t, root, "a/a.go", texts["a/a.go"])
	if vd := bufs.docs["a/a.go"]; vd != nil {
		vd.Close()
		bufs.docs["a/a.go"] = view.NewDocument(texts["a/a.go"], buffer.Options{})
	}
	from := doc
	if err := sess.ReloadWith(load(), nil); err != nil {
		t.Fatal(err)
	}
	doc = sess.Doc()
	if _, ok := src.PatchReload(o, PlanReloadFolding(from, doc, 0, files)); !ok {
		t.Fatalf("premise: PatchReload refused: %s", src.Refusal())
	}
	// Run 2's item changed: the file stays folded, both runs' heads agree
	// (piece 10: an edit inside a folded file leaves it folded)
	if hs := ffHeadFolded(src.Current(), "a/a.go"); !slicesEqual(hs, []bool{true, true}) {
		t.Fatalf("after a patched reload changed run 2: file heads Folded = %v, want [true true]", hs)
	}
}

func slicesEqual(a, b []bool) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
