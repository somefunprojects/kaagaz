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

// The excerpts replaced while their files save, two files at once: an
// unchanged one is not called unsaved changes, an edited one still is, and
// the close waits for both.
func TestTwoFilesExcerptsReplacedDuringTheirSaves(t *testing.T) {
	for _, edited := range []bool{false, true} {
		name := "unchanged"
		if edited {
			name = "edited"
		}
		t.Run(name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			m := newMemStore(nil)
			for _, n := range []string{"a.go", "b.go", "c.go", "d.go"} {
				text, p := "package "+n[:1]+"\n", filepath.Join(root, n)
				if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
				m.set(p, text)
			}
			st := revsaveGatedStore{memStore: m, entered: make(chan struct{}, 2), gate: make(chan struct{})}
			book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer book.Close()
			ag := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
			w, err := New(Config{Root: root, Store: st, Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(), Port: ag, Strict: true}, "a.go")
			if err != nil {
				t.Fatal(err)
			}
			s := newSurface(t, w)
			if err := w.OpenMultibuffer(s.h, []string{"b.go:1-1", "c.go:1-1"}); err != nil {
				t.Fatal(err)
			}
			s.landed()
			names := []string{"b.go", "c.go"}
			for _, n := range names {
				tab := w.tabs[n]
				if edited {
					tab.ed.TextInput().ReplaceText(0, 0, "x")
				}
				if !tab.doc.Save(false) {
					t.Fatal("the save did not start")
				}
				<-st.entered
			}
			if err := w.OpenMultibuffer(s.h, []string{"d.go:1-1"}); err != nil {
				t.Fatal(err)
			}
			s.landed()
			if said := strings.Contains(w.msg, "unsaved changes"); said != edited {
				t.Errorf("edited %v, and the strip says %q", edited, w.msg)
			}
			for _, n := range names {
				if tab := w.tabs[n]; tab == nil || w.fileTab(tab) == nil {
					t.Fatalf("%s was released with its save writing", n)
				}
			}
			closed := make(chan struct{})
			go func() { w.Close(); close(closed) }()
			close(st.gate)
			<-closed
			w.loaders.Wait()
			for _, n := range names {
				want := "package " + n[:1] + "\n"
				if edited {
					want = "x" + want
				}
				if got := m.get(filepath.Join(root, n)); got != want {
					t.Errorf("%s holds %q, want %q", n, got, want)
				}
			}
		})
	}
}
