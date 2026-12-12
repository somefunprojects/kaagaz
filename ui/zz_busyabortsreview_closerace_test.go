package ui

// Review of t3/busy-aborts (d5245b32c): a file read whose name is being
// resolved (readFile, before it takes w.mu) while Close runs. Close's
// abortJobs and cancelLoads come and go inside that window; the read then
// carries on as if the window were open.

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// stallResolve holds the first file system call on target made off the
// calling (UI) goroutine until release is closed; blocked closes when it
// is held. A stalled mount does this for up to resolveBound (10 s).
func stallResolve(t *testing.T, target string) (blocked <-chan struct{}, release func()) {
	t.Helper()
	ui := goid()
	var armed atomic.Bool
	armed.Store(true)
	b := make(chan struct{})
	r := make(chan struct{})
	stop := diskguard.Observe(func(op, path string) {
		if path != target || goid() == ui {
			return
		}
		if armed.CompareAndSwap(true, false) {
			close(b)
			<-r
		}
	})
	var once atomic.Bool
	rel := func() {
		if once.CompareAndSwap(false, true) {
			close(r)
		}
	}
	t.Cleanup(func() { rel(); stop() })
	return b, rel
}

// SMALL (promise: "a file read followed by Close never leaves Loading()
// true for good"). Close's cancelLoads empties w.flights while the read is
// resolving its name; readFile then files the flight again by its entry
// (w.flights[r] = f, no closed check), and finishRead's closed branch
// discards it without forgetting it (discard, not unland). Loading() reads
// true for good after Close.
func TestZZBusyAbortsReviewReadResolvingAtCloseLeavesLoading(t *testing.T) {
	root, w, s := newLibNameLoopWorkspace(t, map[string]string{
		"a.go": defSrc,
		"b.go": "package b\n",
	})
	blocked, release := stallResolve(t, filepath.Join(root, "b.go"))
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: the read never resolved b.go")
	}
	w.Close()
	release()
	w.loaders.Wait()
	if w.Loading() {
		files, other := w.Reading()
		t.Fatalf("Loading() true for good after Close: flights %q, other %d", files, other)
	}
}

// SMALL (promise: "posted after Close" undoes its count / ends its read).
// readFile's branch for an entry open in a tab already (R108: another
// spelling, here a symlink, of the open b.go) appends its landing to w.jobs
// with no closed check. Appended after Close's abortJobs, it is neither run
// nor aborted: the flight never settles (a Load waiting on it, p nil,
// background ctx, waits for good) and Queued() reads true for good.
func TestZZBusyAbortsReviewAliasResolvingAtCloseNeverSettles(t *testing.T) {
	root, w, s := newLibNameLoopWorkspace(t, map[string]string{
		"a.go": defSrc,
		"b.go": "package b\n",
	})
	if err := os.Symlink("b.go", filepath.Join(root, "l.go")); err != nil {
		t.Skip(err)
	}
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.tabs["b.go"] == nil {
		t.Fatal("premise: b.go not open")
	}
	blocked, release := stallResolve(t, filepath.Join(root, "l.go"))
	if err := w.Open(s.h, "l.go", nil); err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	f := w.flights["l.go"]
	w.mu.Unlock()
	if f == nil {
		t.Fatal("premise: no flight for l.go (named before reading?)")
	}
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: the read never resolved l.go")
	}
	w.Close()
	release()
	w.loaders.Wait()
	if f.real != "b.go" {
		t.Skipf("premise: l.go resolved to %q, not the open b.go", f.real)
	}
	select {
	case <-f.done:
	case <-time.After(2 * time.Second):
		t.Errorf("the read of l.go never settles after Close (a waiter on it waits for good)")
	}
	if w.Queued() {
		t.Errorf("Queued() true for good after Close: a landing appended after abortJobs")
	}
}
