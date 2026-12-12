package ui

// Review of t3/busy-aborts (d5245b32c): a job that panics while drain runs
// the queue, in a workspace that keeps going after a panic (not Strict, no
// OnPanic: "edits kept, save them").

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// NIT, not caused by the piece (promise: "however the job ends"). drain
// takes the whole queue and runs it in one loop under the frame's guard: a
// panic in one job's fn drops every job after it in that batch, neither
// run nor aborted. A CheckDisk's naming queued behind it keeps w.checks at
// 1: Busy and Loading read true for good, in an editor that kept going.
func TestZZBusyAbortsReviewPanicInEarlierJobLeaksChecks(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"a.go": defSrc, "b.go": "package b\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	w, err := New(Config{
		Root:  root,
		Store: filestore.Local{},
		Font:  testFont(),
		Book:  book,
		Marks: reviewdoc.NewMemStore(),
		Port:  fake.New(agentport.SessionInfo{ID: "s1", Title: "t1", Active: true, State: agentport.StateIdle}),
	}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	s := newSurface(t, w)
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()

	w.post(func(port.Host) { panic("zz busy-aborts review: a bug in some job") })
	w.CheckDisk("b.go")
	w.bg.Wait() // the naming has queued its job, behind the panicking one
	w.mu.Lock()
	queued, checks := len(w.jobs), w.checks
	w.mu.Unlock()
	if queued != 2 || checks != 1 {
		t.Fatalf("premise: jobs %d checks %d, want 2 and 1", queued, checks)
	}
	s.frame()
	if n, _ := w.Panics(); n == 0 {
		t.Fatal("premise: the panic was not caught by the frame's guard")
	}
	s.frame()
	s.frame()
	w.mu.Lock()
	checks = w.checks
	w.mu.Unlock()
	if checks != 0 || w.Busy() {
		t.Fatalf("a panic in an earlier job left w.checks=%d Busy=%v for good", checks, w.Busy())
	}
}
