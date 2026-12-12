package reviewcomp

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

type memBuffers struct {
	docs map[string]*view.Document
}

func (m *memBuffers) Name(p string) (string, error)               { return p, nil }
func (m *memBuffers) Acquire(name string) (*view.Document, error) { return m.docs[name], nil }
func (m *memBuffers) Release(string)                              {}
func (m *memBuffers) Open(name string) *view.Document             { return m.docs[name] }

func buildReviewDoc(t *testing.T, name string, oldContent, newContent []byte) (*reviewdoc.Doc, *memBuffers) {
	t.Helper()
	root := t.TempDir()
	p := filepath.Join(root, name)
	if err := os.WriteFile(p, oldContent, 0o644); err != nil {
		t.Fatal(err)
	}
	baseID := gitCommitBase(t, root)
	if err := os.WriteFile(p, newContent, 0o644); err != nil {
		t.Fatal(err)
	}
	cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(cs)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := reviewdoc.Build(l, nil, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	vd := view.NewDocument(string(newContent), buffer.Options{})
	t.Cleanup(vd.Close)
	return doc, &memBuffers{docs: map[string]*view.Document{name: vd}}
}
