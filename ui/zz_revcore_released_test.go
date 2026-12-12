package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// R73 promise 4, ordinary save: cmd-S on an unchanged excerpt, then the
// excerpts are replaced while it writes. SaveOwed (ui/buffers.go:218) now
// keeps the file, and the strip says it "has unsaved changes"; it has none.
// On editor nothing is said.
func TestZZRevCoreASaveInFlightIsNotCalledUnsavedChanges(t *testing.T) {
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
	defer func() {
		close(st.gate)
		w.Close()
		w.loaders.Wait()
	}()
	s := newSurface(t, w)
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-1"}); err != nil {
		t.Fatal(err)
	}
	s.landed()
	b := w.tabs["b.go"]
	if b == nil || w.fileTab(b) != nil || b.doc.Modified() {
		t.Fatal("the rig's b.go is not a clean file of the excerpts alone")
	}
	if !b.doc.Save(false) {
		t.Fatal("the save did not start")
	}
	<-st.entered
	if err := w.OpenMultibuffer(s.h, []string{"c.go:1-1"}); err != nil {
		t.Fatal(err)
	}
	s.landed()
	if !b.doc.Modified() && strings.Contains(w.msg, "unsaved changes") {
		t.Errorf("a save in flight of an unchanged file is said as %q", w.msg)
	}
}
