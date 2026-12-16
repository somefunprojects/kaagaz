package gitlist

import (
	"context"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

//go:noinline
func zzRevGitlistDeepPanic(depth int, msg string) {
	if depth <= 0 {
		panic(msg)
	}
	zzRevGitlistDeepPanic(depth-1, msg)
}

// Finding (BIG): onDiskNames (review/gitlist/disk.go:120-136) still defers
// wg.Done() inside fn instead of using safego.GoDone(&wg, ...). When an lstat
// worker panics, wg.Done() runs before safego.report (debug.Stack) and
// failed.CompareAndSwap; wg.Wait() wakes <-done, failed.Load() returns nil,
// and onDiskNames silently returns partial results with err == nil.
func TestZZRevPanicDoneOnDiskReportsWorkerPanic(t *testing.T) {
	dir := t.TempDir()
	l := &Lister{
		top: dir,
		opt: Options{Timeout: 5 * time.Second},
	}
	stop := diskguard.Observe(func(op, _ string) {
		if op == "readdir" {
			zzRevGitlistDeepPanic(300, "zz_rev_panic_done: lstat worker panic")
		}
	})
	defer stop()

	for i := range 20 {
		found, err := l.onDiskNames(context.Background(), []string{"a.txt"}, false)
		if err == nil {
			t.Fatalf("attempt %d: onDiskNames returned nil error (found=%v) after lstat worker panicked: wg.Done ran before onPanic stored failed", i+1, found)
		}
	}
}
