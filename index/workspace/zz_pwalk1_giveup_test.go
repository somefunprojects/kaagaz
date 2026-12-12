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

// Promise 5 & Open Questions 1/4: when an earlier directory hangs and gives up
// with ErrTimeout, the walk must end within ~IOTimeout rather than continuing
// to stat every remaining file in a sibling directory's GuardEach batch.
func TestZZPwalk1HungStatDoesNotWaitForSlowSiblingBatch(t *testing.T) {
	dir := gitRepo(t)
	put(t, filepath.Join(dir, "a", "hang.txt"), "a\n")
	for i := 0; i < 30; i++ {
		put(t, filepath.Join(dir, "b", fmt.Sprintf("f%02d.txt", i)), "b\n")
	}

	withWalk(t, 8, 64)
	w := openWS(t, dir)
	refreshed(t, w)

	old := gitobj.IOTimeout
	gitobj.IOTimeout = 40 * time.Millisecond
	t.Cleanup(func() { gitobj.IOTimeout = old })
	limit := gitobj.IOTimeout

	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)

	var hung atomic.Bool
	var bStatsAfterGiveUp atomic.Int32
	var aHungAt atomic.Int64
	hooks(t, func(op, rel string) {
		if op == "stat" && rel == "a/hang.txt" && hung.CompareAndSwap(false, true) {
			aHungAt.Store(time.Now().UnixNano())
			<-release
			return
		}
		if op == "stat" && strings.HasPrefix(rel, "b/") {
			if t0 := aHungAt.Load(); t0 != 0 && time.Since(time.Unix(0, t0)) > 2*limit {
				bStatsAfterGiveUp.Add(1)
			}
			// Well under IOTimeout per stat, ~600ms total across 30 files.
			time.Sleep(20 * time.Millisecond)
		}
	}, nil)

	start := time.Now()
	_, err := w.Refresh(context.Background())
	took := time.Since(start)
	unblock()

	if !errors.Is(err, gitobj.ErrTimeout) {
		t.Fatalf("Refresh: %v, want ErrTimeout", err)
	}
	if took > 250*time.Millisecond {
		t.Fatalf("Refresh took %v after a/hang.txt timed out at %v (%d b/ stats ran after give-up)", took, gitobj.IOTimeout, bStatsAfterGiveUp.Load())
	}
}

// Open Questions 1/4: listJob calls readIgnores without checking pw.past(d.rel),
// so a later directory whose listing finishes after an earlier directory already
// timed out still opens and reads its .gitignore file.
func TestZZPwalk1GiveUpSkipsLaterReadIgnores(t *testing.T) {
	dir := gitRepo(t)
	put(t, filepath.Join(dir, "a", "f.txt"), "a\n")
	put(t, filepath.Join(dir, "b", "c", ".gitignore"), "*.tmp\n")
	put(t, filepath.Join(dir, "b", "c", "x.txt"), "x\n")

	withWalk(t, 8, 64)
	w := openWS(t, dir)

	old := gitobj.IOTimeout
	gitobj.IOTimeout = 80 * time.Millisecond
	t.Cleanup(func() { gitobj.IOTimeout = old })

	aStarted := make(chan struct{})
	release := make(chan struct{})
	var startOnce, relOnce sync.Once
	unblock := func() { relOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)

	var aHungAt atomic.Int64
	var readIgnAfterGiveUp atomic.Bool
	hooks(t, func(op, rel string) {
		if op != "readdir" {
			return
		}
		switch rel {
		case "a":
			startOnce.Do(func() {
				aHungAt.Store(time.Now().UnixNano())
				close(aStarted)
			})
			<-release
		case "b":
			<-aStarted
			time.Sleep(50 * time.Millisecond) // < IOTimeout (80ms)
		case "b/c":
			time.Sleep(60 * time.Millisecond) // < IOTimeout (80ms), finishes at ~110ms > 80ms
		}
	}, func(op, rel string) {
		if op == "read" && rel == "b/c/.gitignore" {
			if t0 := aHungAt.Load(); t0 != 0 && time.Since(time.Unix(0, t0)) > gitobj.IOTimeout {
				readIgnAfterGiveUp.Store(true)
			}
		}
	})

	_, err := w.Refresh(context.Background())
	unblock()

	if !errors.Is(err, gitobj.ErrTimeout) {
		t.Fatalf("Refresh: %v, want ErrTimeout", err)
	}
	if readIgnAfterGiveUp.Load() {
		t.Fatalf("listJob read b/c/.gitignore after earlier directory a had already timed out")
	}
}
