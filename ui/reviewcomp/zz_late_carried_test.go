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
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// SMALL (17502f173 / added-tint): builder.carried calls car.Carry(r[1]) which
// uses ToBuffer(r[1], false) instead of ToBuffer(r[1], true). When the document
// lags an agent's deletion immediately after a part (so f.Disk still has an
// extra line at r[1] that fd.Disk deleted), fd.Map stops the excerpt focus
// before that line while carried shifts the range end past it. shownOf then
// skips that line in sh.post, making Snapshot.Drifted return true on a clean
// buffer.
func TestZZLateCarriedEndOffsetCausesFalseDrift(t *testing.T) {
	baseText := "package p\n\nfunc A() int {\n\treturn 1\n\t// extra\n}\n// tail\n"
	diskText := "package p\n\nfunc A() int {\n\treturn 2\n}\n// tail\n"
	docText := "package p\n\nfunc A() int {\n\treturn 2\n\t// extra\n}\n// tail\n"

	dir := t.TempDir()
	writeFile := func(rel, s string) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("a.go", baseText)
	baseID := gitCommitBase(t, dir)
	writeFile("a.go", diskText)

	cs, err := changeset.Load(context.Background(), dir, baseID, "", changeset.Options{Git: diskGit})
	if err != nil {
		t.Fatal(err)
	}
	an := gounits.NewAnalyses()
	defer an.Done()
	l, err := ledger.Build(gounits.SplitWith(cs, an))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{Analyses: an})
	if err != nil {
		t.Fatal(err)
	}
	doc := sess.Doc()
	if len(doc.Items) == 0 {
		t.Fatal("premise: no items in doc")
	}

	vd := view.NewDocument(docText, buffer.Options{})
	defer vd.Close()
	bufs := &lazyMemBuffers{
		t:     t,
		texts: map[string]string{"a.go": docText},
		docs:  map[string]*view.Document{"a.go": vd},
	}

	src := New(bufs)
	snap := src.Update(doc, Options{Context: 1})
	if vd.Modified() {
		t.Fatal("premise: document should be clean")
	}
	it := doc.Items[0]
	if snap.Drifted(it.Content) {
		t.Fatalf("clean buffer reported Drifted=true due to carried end-offset using end=false")
	}
}
