package embed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
)

// Reviewer (rev-h12): embed/README.md "A notes folder shared by sessions",
// sentence by sentence where the code can be asked.

// "the later save writes its own text over the other's change wherever
// both changed the same lines or the saver had not brought the change in
// yet": so where the saver had brought in a change to other lines, both
// are kept.
func TestZZRevH12TwoEditorsOtherLinesMerged(t *testing.T) {
	root := notesRoot(t)
	r1 := newRig(t, Options{Root: root, StateDir: t.TempDir()})
	r2 := newRig(t, Options{Root: root, StateDir: t.TempDir()})
	r1.open("a.md", Lines{From: 1, To: 1})
	r2.open("a.md", Lines{From: 3, To: 3})
	r1.typeOK("ONE ")
	r1.state("r1 unsaved", func(s State) bool { return s.Dirty })
	r2.typeOK("THREE ")
	r2.state("r2 unsaved", func(s State) bool { return s.Dirty })
	if err := r2.ed.Run(CmdSave); err != nil {
		t.Fatal(err)
	}
	r2.state("r2 saved", func(s State) bool { return !s.Dirty })
	waitFor(t, "r1 brought r2's change in", func() bool { return strings.Contains(r1.text(), "THREE ") })
	if err := r1.ed.Run(CmdSave); err != nil {
		t.Fatal(err)
	}
	r1.state("r1 saved", func(s State) bool { return !s.Dirty })
	b, _ := os.ReadFile(filepath.Join(root, "a.md"))
	if got := string(b); got != "ONE \ntwo\nTHREE \n" {
		t.Fatalf("disk %q: a change to other lines, brought in, was lost (strip %q)", got, strip(r1))
	}
}

// "One Book serves one live Editor: New refuses a Book another live Editor
// holds (ErrBookInUse)." True only once branch h11-book lands; on h12-notes
// a second live Editor takes the same Book.
func TestZZRevH12BookInUseRefused(t *testing.T) {
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	root := notesRoot(t)
	newRig(t, Options{Root: root, Book: book})
	ed, err := New(Options{Root: root, Book: book})
	if err == nil {
		closeOK(t, ed)
		<-ed.Done()
		t.Fatal("New took a Book another live Editor holds (README: refused, ErrBookInUse)")
	}
}

// "...or the saver had not brought the change in yet": the saver saves at
// once after the other's save, before its store looks again. Pinned here so
// the sentence is checked whichever way the code goes: other lines.
func TestZZRevH12TwoEditorsOtherLinesSaveFirst(t *testing.T) {
	root := notesRoot(t)
	r1 := newRig(t, Options{Root: root, StateDir: t.TempDir()})
	r2 := newRig(t, Options{Root: root, StateDir: t.TempDir()})
	r1.open("a.md", Lines{From: 1, To: 1})
	r2.open("a.md", Lines{From: 3, To: 3})
	r1.typeOK("ONE ")
	r1.state("r1 unsaved", func(s State) bool { return s.Dirty })
	r2.typeOK("THREE ")
	r2.state("r2 unsaved", func(s State) bool { return s.Dirty })
	if err := r2.ed.Run(CmdSave); err != nil {
		t.Fatal(err)
	}
	r2.state("r2 saved", func(s State) bool { return !s.Dirty })
	brought := strings.Contains(r1.text(), "THREE ")
	if err := r1.ed.Run(CmdSave); err != nil {
		t.Fatal(err)
	}
	r1.state("r1 saved", func(s State) bool { return !s.Dirty })
	b, _ := os.ReadFile(filepath.Join(root, "a.md"))
	t.Logf("brought in before save: %v; disk %q; r1 strip %q", brought, string(b), strip(r1))
	if !brought && string(b) != "ONE \ntwo\nthree\n" {
		t.Fatalf("README: the saver had not brought the change in, so its text writes over it; disk %q", string(b))
	}
}
