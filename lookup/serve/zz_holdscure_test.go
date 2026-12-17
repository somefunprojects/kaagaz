package serve

// Reviewer tests (Opus 5.5, t3/open-two-editors 4d86cbb32, the cure lines:
// Handle.Holds, Client.Exited, openFunc's may and !Holds): failing tests only.

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/lookup/front"
)

// SMALL (red on 4d86cbb32 and on the base's openFunc): Holds counts a click
// waiting on a start as "something comes", but a waiting click can leave
// (the person moves on, its budget ends) before the start ends. The other
// editor's open during the start asked nothing; the start then succeeds
// with no question to load the worktree, so gopls runs with nothing loaded
// and both editors keep saying "starting" until the next open or click.
// Not the admitted "doomed start" case: this start succeeds.
func TestZZHoldsCureCancelledWaiterSilencesOpen(t *testing.T) {
	r1, r2, _ := twoEditors(t, front.Options{})
	if err := os.WriteFile(filepath.Join(r1.dir, "hold_init"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clicked := make(chan struct{})
	go func() { // editor 1's click: starts gopls and waits on it
		defer close(clicked)
		_, _ = r1.lk.DefAt(ctx, "a.go", 1, 1, "")
	}()
	waitFile(t, filepath.Join(r1.dir, "init_held"))
	r1.statusSeq(front.StatusStarting)
	r2.statusSeq(front.StatusStarting)
	r2.open(r2.abs("b.go")) // Holds: editor 1's click waits on the start
	r2.quiet("editor 2's open during the start", 0)
	cancel() // the click is given up while the start runs
	<-clicked
	r1.letInit()
	for end := time.Now().Add(15 * time.Second); r2.h.Gopls() == nil; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("premise: the start did not end with gopls running (status %q)", r2.h.Status())
		}
	}
	for end := time.Now().Add(3 * time.Second); r2.h.Status() != front.StatusReady; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("editor 2's open during the start was silenced by Holds and nothing loaded its worktree: "+
				"gopls runs, Holds=%v, editor 2 says %q, DefAt asked %d", r2.h.Holds(), r2.h.Status(), r2.spy.count())
		}
	}
}

// SMALL, admitted residual (b)'s mechanism newly reached from "starting"
// (red on 4d86cbb32, green on the base's openFunc): a start that ended with
// nobody (editor 1 closed during it) leaves editor 2 told "starting" and the
// folder forgotten. The host's StopNow in editor 2 then finds no folder and
// says nothing, so editor 2 still reads "starting". The base's may() kept
// opens silent at "starting"; the cure lets "starting" through, Holds is
// false (nothing runs), and editor 2's next open starts gopls after the
// host's StopNow.
func TestZZHoldsCureStopNowAfterEmptyStartStillStarts(t *testing.T) {
	r1, r2, _ := twoEditors(t, front.Options{})
	if err := os.WriteFile(filepath.Join(r1.dir, "hold_init"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r1.open(r1.abs("a.go"))
	waitFile(t, filepath.Join(r1.dir, "init_held"))
	r1.statusSeq(front.StatusStarting)
	r2.statusSeq(front.StatusStarting)
	r1.close()
	r1.warmEnded()
	r1.letInit()
	r1.waitLog("exit", 1)
	for end := time.Now().Add(15 * time.Second); r2.h.Gopls() != nil; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("premise: gopls did not stop after its start ended with nobody")
		}
	}
	time.Sleep(200 * time.Millisecond) // the reap's forget
	if st := r2.h.Status(); st != front.StatusStarting {
		t.Fatalf("premise: editor 2 is told %q, want the stale starting", st)
	}
	r2.h.StopNow() // the host stops gopls for editor 2
	r2.open(r2.abs("b.go"))
	time.Sleep(500 * time.Millisecond)
	if n := r2.count("start"); n != 1 || r2.h.Gopls() != nil {
		t.Fatalf("an open after the host's StopNow started gopls: starts=%d (want 1), status %q, DefAt asked %d",
			n, r2.h.Status(), r2.spy.count())
	}
}
