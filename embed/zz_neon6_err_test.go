// Promise 4: Err after Done names what may not be kept ("maybe kept" for a
// write already past its last check at Done); never names something that was kept.
package embed

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
)

// TestZZNeon6CommentsAppendPastLiveAtDoneSaysMaybeKept checks Promise 4 for
// comments.jsonl: when a journal append is already past its last live() check
// (at finalStep) when Done closes, Err() must say "maybe kept" for the
// in-flight comments.jsonl write rather than asserting "(each comment was
// written when made)".
func TestZZNeon6CommentsAppendPastLiveAtDoneSaysMaybeKept(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	r.open("a.go", Lines{From: 2, To: 2})
	r.settle()

	entered := make(chan struct{})
	release := make(chan struct{})
	var relOnce sync.Once
	let := func() { relOnce.Do(func() { close(release) }) }
	t.Cleanup(func() {
		let()
		stateJobHook.Store(nil)
	})
	var triggered atomic.Bool
	hook := func(d, what string) {
		if filepath.Clean(d) == filepath.Clean(r.ed.state.dir) && what == "comments.jsonl" && triggered.CompareAndSwap(false, true) {
			close(entered)
			<-release
		}
	}
	stateJobHook.Store(&hook)

	addDone := make(chan error, 1)
	go func() {
		_, err := r.ed.bk().Add("a.go", comments.Selection{Start: 0, End: 5, Quote: "packa"}, "in-flight at Done", comments.Human)
		addDone <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: comments.jsonl append never reached finalStep")
	}

	closeOK(t, r.ed)
	select {
	case <-r.ed.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("Done never closed while comments.jsonl append was stalled")
	}

	gotErr := r.ed.Err()
	let()
	if err := <-addDone; err != nil {
		t.Fatalf("E1 Book.Add returned %v", err)
	}
	if !errors.Is(gotErr, ErrNotKept) {
		t.Fatalf("Err() = %v, want ErrNotKept", gotErr)
	}
	if !strings.Contains(strings.ToLower(gotErr.Error()), "maybe kept") {
		t.Fatalf("Promise 4: comments.jsonl write was past live() at Done, yet Err() omits 'maybe kept': %v", gotErr)
	}
}
