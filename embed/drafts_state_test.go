package embed

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
)

// The comment counts come from the Book from New on: with the reopened
// tab's read held (no workspace yet) State says the drafts, the sent one
// and its batch at once, and they never dip when the workspace arrives.
func TestStateCountsBeforeTheWorkspace(t *testing.T) {
	st := &gatedReadStore{memStore: newMemStore(map[string]string{"/mem/ws/a.go": sample}), slow: "/mem/ws/a.go", release: make(chan struct{})}
	close(st.release)
	dir := filepath.Join(t.TempDir(), "state")
	r := newRig(t, Options{Root: "/mem/ws", Store: st, StateDir: dir})
	r.comment("a.go", Lines{From: 3, To: 3}, "sent")
	r.ed.Send()
	r.state("sent", func(s State) bool { return s.Sent == 1 })
	r.comment("a.go", Lines{From: 5, To: 5}, "draft")
	last := r.ed.State().Last
	r.closeNow()

	st.release = make(chan struct{})
	r2 := newRig(t, Options{Root: "/mem/ws", Store: st, StateDir: dir})
	s := r2.ed.State() // at once
	if r2.ed.cl.ws.Load() != nil {
		t.Fatal("the workspace was made: the read was not held")
	}
	if s.Drafts != 1 || s.Sent != 1 || s.Comments != 2 || s.Batches != 1 || s.Last.ID != last.ID {
		t.Fatalf("before the workspace: %+v (last before close %+v)", s, last)
	}
	close(st.release)
	r2.state("the workspace's", func(s State) bool { return s.Path == "a.go" })
	for _, ev := range r2.h.seen(EvComments) {
		if c := ev.State; c.Drafts != 1 || c.Sent != 1 || c.Comments != 2 {
			t.Fatalf("a dip or a double count: %+v", c)
		}
	}
	if s := r2.ed.State(); s.Drafts != 1 || s.Sent != 1 || s.Comments != 2 || s.Batches != 1 {
		t.Fatalf("after: %+v", s)
	}
}

// A host's Book in memory with a draft, given to a new Editor that opens
// nothing: State says it, Sleep refuses for it, Close's ErrUnsent counts
// it: one source, the Book.
func TestDraftsOneSourceBeforeTheWorkspace(t *testing.T) {
	root := localRoot(t)
	book, _ := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	defer book.Close()
	r := newRig(t, Options{Root: root, Book: book})
	r.comment("a.go", Lines{From: 3, To: 3}, "the host's")
	r.closeNow()
	ed, err := newEditor(Options{Root: root, Book: book}, (&fakeMaker{}).make)
	if err != nil {
		t.Fatal(err)
	}
	if d := ed.State().Drafts; d != 1 {
		t.Fatalf("State().Drafts %d", d)
	}
	if err := ed.Sleep(); !errors.Is(err, ErrNotAsleep) || !strings.Contains(err.Error(), "1 comments kept in memory only") {
		t.Fatalf("Sleep: %v", err)
	}
	closeOK(t, ed)
	<-ed.Done()
	if err := ed.Err(); err != nil {
		t.Fatalf("Err with the host's Book: %v", err) // the host's Book keeps it: no ErrUnsent
	}
}
