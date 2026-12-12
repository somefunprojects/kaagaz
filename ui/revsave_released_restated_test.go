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
	"github.com/somefunprojects/kaagaz/view"
)

// Restated from TestZZRevSaveAReleasedFilesSaveIsWaitedForAtClose
// (zz_revsave_released_test.go), whose rig started the save with a clean
// tab's cmd-S over a deleted file: premise gone by the front's ruling
// amending R39 (1), 2026-12-10 (that cmd-S refuses, asserted here). The
// promise kept: a released file's in-flight save is waited for at close.
// The save in flight is a clean tab's cmd-S of its own file (nothing
// changed on disk), so the tab is not Modified and is released; typing
// first would keep the tab. The close-waits half is the original's.
func TestRevSaveAReleasedFilesSaveIsWaitedForAtCloseRestated(t *testing.T) {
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
	if b.doc.Save(false) || b.doc.CleanRefusal() == "" {
		t.Error("a clean tab's cmd-S over the deleted file did not refuse")
	}
	b.doc.WaitSave()
	m.set(b.doc.Path, "package b\n") // the file comes back as the tab shows it
	b.doc.CheckDisk()
	b.doc.MergeDisk(view.Agent)
	b.doc.WaitSave()
	if b.doc.DiskConflict() || b.doc.Modified() {
		t.Fatal("premise: the file that came back is not the tab's, clean")
	}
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
