package ui

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/view"
)

// A clean file deleted on disk has a disk conflict: CloseState reports
// DiskConflict and Asks, and FileState.Clean is false so a close does not
// silently drop it.
func TestCloseStateCleanDeletedOnDiskAsks(t *testing.T) {
	w, s := newTabs(t, "a.go")
	a := s.open("a.go")
	s.settle()
	if err := os.Remove(a.doc.Path); err != nil {
		t.Fatal(err)
	}
	a.doc.CheckDisk()
	s.settle()

	cs := a.doc.CloseState()
	if !cs.DiskConflict {
		t.Fatalf("CloseState().DiskConflict = false, want true (state %+v)", cs)
	}
	if !cs.Asks() {
		t.Fatalf("CloseState().Asks() = false, want true for clean deleted-on-disk file (state %+v)", cs)
	}
	for _, fs := range w.CloseStates() {
		if fs.Path == "a.go" && fs.Clean() {
			t.Fatalf("FileState.Clean() = true for conflicted a.go (state %+v)", fs.State)
		}
	}
}

// SaveDocs refuses a document with a disk conflict instead of calling
// Save(false) and overwriting or recreating the file on disk.
func TestSaveDocsRefusesDiskConflictWithoutRecreating(t *testing.T) {
	for _, dirty := range []bool{false, true} {
		name := "clean"
		if dirty {
			name = "dirty"
		}
		t.Run(name, func(t *testing.T) {
			w, s := newTabs(t, "a.go")
			a := s.open("a.go")
			if dirty {
				a.ed.ReplaceText(0, 0, "// edit\n")
			}
			s.settle()
			p := a.doc.Path
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			a.doc.CheckDisk()
			s.settle()
			if !a.doc.DiskConflict() {
				t.Fatalf("premise: DiskConflict = false")
			}

			res := w.SaveDocs(context.Background(), []*view.Document{a.doc})
			if len(res) != 1 || res[0].Outcome != FileRefused || res[0].Why == "" {
				t.Fatalf("SaveDocs on conflicted doc = %+v, want FileRefused with Why", res)
			}
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Fatalf("SaveDocs recreated deleted file %s (stat err: %v)", p, err)
			}
		})
	}
}

// DiscardDocs settles promptly with FileDiscarded when Store.Read fails
// during Document.Discard (e.g. deleted file), instead of spinning until
// SaveWait times out with FileTimedOut.
func TestDiscardDocsSettlesWhenReadFails(t *testing.T) {
	loadbudget.Watch(t)
	w, s := newTabs(t, "a.go")
	a := s.open("a.go")
	a.ed.ReplaceText(0, 0, "// edit\n")
	s.settle()
	if err := os.Remove(a.doc.Path); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	res := w.DiscardDocs(context.Background(), []*view.Document{a.doc})
	elapsed := time.Since(start)
	if len(res) != 1 || res[0].Outcome != FileDiscarded {
		t.Fatalf("DiscardDocs with failing Read = %+v (in %v), want FileDiscarded", res, elapsed)
	}
	if elapsed > loadbudget.Budget(2*time.Second) {
		t.Fatalf("DiscardDocs took %v, want prompt settle without waiting for SaveWait", elapsed)
	}
	for _, fs := range w.CloseStates() {
		if fs.Path == "a.go" && !fs.Clean() {
			t.Fatalf("after DiscardDocs, a.go is not Clean: %+v", fs.State)
		}
	}
}
