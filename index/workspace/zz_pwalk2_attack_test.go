package workspace

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// Promise 4: Refresh returns within the serial walk's bound. When every
// stat hangs (a dead mount), the serial walk gives up at the first one,
// one time limit in. The parallel walk runs stat jobs last-in first-out,
// so it starts with the directories latest in walk order; each give-up
// only abandons what lies after it, and every stat job before it still
// runs and hangs its own time limit, eight at a time, back toward the
// first directory.
func TestZZPwalk2HangEverywhereWithinSerialBound(t *testing.T) {
	dir := gitRepo(t)
	for i := 0; i < 64; i++ {
		put(t, filepath.Join(dir, fmt.Sprintf("d%02d", i), "f.txt"), fmt.Sprintf("%d\n", i))
	}
	withWalk(t, 8, 64)
	w := openWS(t, dir)
	refreshed(t, w)

	old := gitobj.IOTimeout
	gitobj.IOTimeout = 60 * time.Millisecond
	t.Cleanup(func() { gitobj.IOTimeout = old })
	limit := gitobj.IOTimeout

	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	var hangs atomic.Int32
	hooks(t, func(op, rel string) {
		if op == "stat" && strings.HasSuffix(rel, "/f.txt") {
			hangs.Add(1)
			<-release
		}
	}, nil)

	took := map[int]time.Duration{}
	for _, n := range []int{1, 8} {
		walkWorkers = n
		start := time.Now()
		_, err := w.Refresh(context.Background())
		took[n] = time.Since(start)
		if !errors.Is(err, gitobj.ErrTimeout) {
			t.Fatalf("workers %d: Refresh: %v, want ErrTimeout", n, err)
		}
	}
	if took[8] > 3*limit {
		t.Fatalf("every stat hangs: serial walk gave up in %v, parallel in %v (time limit %v, %d hung stats in all)", took[1], took[8], limit, hangs.Load())
	}
}

// Promise 4: an abandoned call's worker writes no walker state and reads
// nothing the next Refresh writes. A stat job abandoned mid-run (a give-up
// before it in walk order) finishes its step after Refresh has returned,
// then looks up each stat'ed file in the workspace's entries, which the
// next Refresh replaces. Red under -race only.
func TestZZPwalk2AbandonedStatJobReadsNothingTheNextRefreshWrites(t *testing.T) {
	dir := gitRepo(t)
	put(t, filepath.Join(dir, "a", "x.txt"), "a\n")
	for i := 0; i < 3; i++ {
		put(t, filepath.Join(dir, "b", fmt.Sprintf("f%d.txt", i)), "b\n")
	}
	withWalk(t, 8, 64)
	w := openWS(t, dir)
	refreshed(t, w)

	old := gitobj.IOTimeout
	gitobj.IOTimeout = 400 * time.Millisecond
	t.Cleanup(func() { gitobj.IOTimeout = old })

	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	aHung := make(chan struct{})
	var aGo, f0Go, f1Go atomic.Bool // the first walk's calls only (a Once would hold the next walk's)
	var aAt atomic.Int64
	hooks(t, func(op, rel string) {
		switch {
		case op == "readdir" && rel == "a":
			if aGo.CompareAndSwap(false, true) {
				aAt.Store(time.Now().UnixNano())
				close(aHung)
				<-release // a's listing gives up at its time limit
			}
		case op == "stat" && rel == "b/f0.txt":
			if f0Go.CompareAndSwap(false, true) {
				<-aHung
				time.Sleep(100 * time.Millisecond)
			}
		case op == "stat" && rel == "b/f1.txt":
			// Begins about 100 ms after a's hang: it ends after Refresh has
			// returned (a's limit, 400 ms) and before its own (500 ms). A
			// sleep, not a channel: nothing orders it after the next walk.
			if f1Go.CompareAndSwap(false, true) {
				time.Sleep(time.Until(time.Unix(0, aAt.Load()).Add(450 * time.Millisecond)))
			}
		}
	}, nil)

	_, err := w.Refresh(context.Background())
	if !errors.Is(err, gitobj.ErrTimeout) {
		t.Fatalf("Refresh: %v, want ErrTimeout", err)
	}
	// The next Refresh, while b's abandoned stat job still sleeps in f1.
	if _, err := w.Refresh(context.Background()); err != nil {
		t.Fatalf("second Refresh: %v", err)
	}
	time.Sleep(300 * time.Millisecond) // the abandoned job wakes and ends
}
