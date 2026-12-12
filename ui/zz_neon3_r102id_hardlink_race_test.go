package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func gatedLocalWorkspace(t *testing.T, files map[string]string) (*Workspace, *gateStore, *surface) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range files {
		p := filepath.Join(root, filepath.FromSlash(k))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g := newGateStore(filestore.Local{Poll: 0})
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
	w, err := New(Config{Root: root, Store: g, Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(), Port: agent, Strict: true}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close(); book.Close() })
	return w, g, newSurface(t, w)
}

// Concurrent opens of two hard links to the same file race through readFile
// before either lands in w.names. Front ruling R108 (expectation rewritten):
// hard links are two documents, so both reads land, each its own tab and
// its own Document.
func TestZZNeon3R102IDConcurrentHardLinkOpensCreateTwoDocuments(t *testing.T) {
	w, g, s := gatedLocalWorkspace(t, map[string]string{
		"a.go":  "package a\n",
		"h1.go": "package h\n",
	})
	p1 := filepath.Join(w.cfg.Root, "h1.go")
	p2 := filepath.Join(w.cfg.Root, "h2.go")
	if err := os.Link(p1, p2); err != nil {
		t.Skip(err)
	}

	g1 := g.gate(p1)
	g2 := g.gate(p2)

	if err := w.Open(s.h, "h1.go", nil); err != nil {
		t.Fatal(err)
	}
	if err := w.Open(s.h, "h2.go", nil); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r1, _ := g.count(p1)
		r2, _ := g.count(p2)
		if r1 > 0 && r2 > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	r1, _ := g.count(p1)
	r2, _ := g.count(p2)
	if r1 == 0 || r2 == 0 {
		close(g1)
		close(g2)
		t.Fatalf("both reads did not start concurrently: h1=%d h2=%d", r1, r2)
	}

	close(g1)
	close(g2)
	s.settle()

	if w.tabs["h1.go"] == nil || w.tabs["h2.go"] == nil || w.tabs["h1.go"].doc == w.tabs["h2.go"].doc {
		t.Fatalf("front ruling R108: concurrent opens of a hard-link pair are two documents, each its own tab: %q", stripNames(w))
	}
}
