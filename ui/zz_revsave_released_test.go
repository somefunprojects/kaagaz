package ui

import (
	"context"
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

type revsaveGatedStore struct {
	*memStore
	entered, gate chan struct{}
}

func (s revsaveGatedStore) Replace(ctx context.Context, name string, e filestore.Expect, h filestore.Hash, b []byte, o filestore.Options) (filestore.Result, error) {
	select {
	case s.entered <- struct{}{}:
	default:
	}
	<-s.gate
	return s.memStore.Replace(ctx, name, e, h, b, o)
}

// A file open only in excerpts is closed when the excerpts go (`dt show`
// replaces them, the review's pane is rebuilt) unless it is Modified. A
// save can be in flight for a file that is not: cmd-S writes a deleted file
// again ("keep yours"). sweep takes the tab out
// and closes the document on a loader, which Workspace.Close does not wait
// for: the close path returns and the process exits with the asked save
// unfinished, and Loop.Close no longer has the tab to say it of. Older.
func TestZZRevSaveAReleasedFilesSaveIsWaitedForAtClose(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := newMemStore(nil)
	for _, n := range []string{"a.go", "b.go", "c.go"} {
		text, p := "package "+n[:1]+"\n", filepath.Join(root, n)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		m.set(p, text)
	}
	st := revsaveGatedStore{memStore: m, entered: make(chan struct{}, 1), gate: make(chan struct{})}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
	w, err := New(Config{Root: root, Store: st, Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(), Port: agent, Strict: true}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	released := false
	defer func() {
		if !released {
			close(st.gate)
		}
		w.Close()
		w.loaders.Wait()
	}()
	s := newSurface(t, w)
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-1"}); err != nil {
		t.Fatal(err)
	}
	s.landed()
	b := w.tabs["b.go"]
	if b == nil || w.fileTab(b) != nil {
		t.Fatal("the rig's b.go is not a file of the excerpts alone")
	}
	m.mu.Lock()
	delete(m.files, b.doc.Path)
	m.mu.Unlock()
	b.doc.CheckDisk()
	if !b.doc.Save(false) {
		t.Fatal("the save did not start")
	}
	<-st.entered
	if b.doc.Modified() {
		t.Fatal("the rig's b.go is modified: it would keep its tab")
	}
	if err := w.OpenMultibuffer(s.h, []string{"c.go:1-1"}); err != nil {
		t.Fatal(err)
	}
	s.landed()
	closed := make(chan struct{})
	go func() {
		w.Close()
		close(closed)
	}()
	select {
	case <-closed:
		t.Error("the close path returned with the asked save still writing: the process exits now and the save is lost, unsaid")
	case <-time.After(500 * time.Millisecond):
	}
	released = true
	close(st.gate)
	<-closed
}
