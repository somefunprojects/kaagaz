package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func newNFR1Workspace(t *testing.T, root string, st filestore.Store) (*Workspace, *surface) {
	t.Helper()
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	w, err := New(Config{
		Root:   root,
		Store:  st,
		Font:   testFont(),
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   fake.New(agentport.SessionInfo{ID: "s1", Title: "t1", Active: true, State: agentport.StateIdle}),
		Strict: true,
	}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	s := newSurface(t, w)
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.frame()
	s.settle()
	return w, s
}

func nfR1Root(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range nfFiles {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// BIG-on-editor (breaks "a missing folder is made at the first save" on
// confined Local{Root} stores such as remote/server/fs.go:103):
// view/filestore/local.go:888 guards makeFolders with l.Root == "", so
// cmd-S on a new file in a missing folder fails permanently with ENOENT
// (turned into a misleading "is not the file this tab read its text from"
// away prompt that loops on every subsequent cmd-S).
func TestZZNewFileR1ConfinedStoreMissingFolderSave(t *testing.T) {
	root := nfR1Root(t)
	w, s := newNFR1Workspace(t, root, filestore.Local{Root: root, Poll: time.Hour})
	s.nf("x/y/z.go")
	s.typ("hi\n")
	s.tap("cmd-S")
	if !onDisk(root, "x/y/z.go") {
		st, why := w.cur.doc.Status()
		t.Fatalf("BIG-on-editor: confined Local{Root} failed to create missing folder at first save: status=%v why=%q msg=%q", st, why, w.Message())
	}
}
