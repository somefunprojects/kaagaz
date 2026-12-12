//go:build unix

package filestore

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Review of t3/watch-stat (the stat-keyed watch). Failing tests only.
//
// The old Watch ran one goroutine per watched file. The new one runs one
// poller per (sys, Root, Poll) for every watch in the process, and calls
// each file's stat, read and panic report on that one goroutine.

// wstSys is the host's disk with one folder that can be made to hang (a
// network mount that stopped answering, a disk that went to sleep) or to
// panic. It does not implement pathStatter, so Stat goes through OpenDir.
type wstSys struct {
	sys
	mu    sync.Mutex
	dir   string
	hang  chan struct{} // non-nil: OpenDir(dir) waits for it
	panic bool          // OpenDir(dir) panics
}

func (h *wstSys) OpenDir(p string) (int, error) {
	h.mu.Lock()
	hang, boom := h.hang, h.panic
	mine := filepath.Clean(p) == h.dir
	h.mu.Unlock()
	if mine && boom {
		panic("wst: the look at this folder panics")
	}
	if mine && hang != nil {
		<-hang
	}
	return h.sys.OpenDir(p)
}

func wstTwoEditors(t *testing.T) (hs *wstSys, a, b string) {
	t.Helper()
	top := t.TempDir()
	dirA, dirB := filepath.Join(top, "a"), filepath.Join(top, "b")
	for _, d := range []string{dirA, dirB} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	a, b = filepath.Join(dirA, "a.txt"), filepath.Join(dirB, "b.txt")
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, []byte("old\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return &wstSys{sys: hostSys(), dir: dirA}, a, b
}

func wstWaitNotice(ch <-chan Identity, d time.Duration) bool {
	select {
	case <-ch:
		return true
	case <-time.After(d):
		return false
	}
}

// Two editors in one process (same disk, same poll, their own OnPanic).
// Editor A has a file on a folder that stops answering. Editor B's file is
// then changed by another program. B must still be told: before this change
// each watch had its own goroutine, and a hung look held up only itself.
func TestZZWstHungFileStallsOtherEditorsNotices(t *testing.T) {
	hs, a, b := wstTwoEditors(t)
	const poll = 20 * time.Millisecond
	edA := Local{Poll: poll, sys: hs, OnPanic: func(string, any, []byte) {}}
	edB := Local{Poll: poll, sys: hs, OnPanic: func(string, any, []byte) {}}

	cancelA, err := edA.Watch(a, func(Identity) {})
	if err != nil {
		t.Fatal(err)
	}
	gotB := make(chan Identity, 64)
	cancelB, err := edB.Watch(b, func(id Identity) {
		select {
		case gotB <- id:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	t.Cleanup(func() {
		close(gate) // let the poller go before the watches are stopped
		cancelA()
		cancelB()
	})

	// Premise: with nothing hung, B hears of a change.
	if err := os.WriteFile(b, []byte("first change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !wstWaitNotice(gotB, 3*time.Second) {
		t.Fatal("premise: B was not told of a change with nothing hung")
	}
	for len(gotB) > 0 {
		<-gotB
	}

	hs.mu.Lock()
	hs.hang = gate
	hs.mu.Unlock()
	time.Sleep(5 * poll) // the look at A's folder is now waiting

	if err := os.WriteFile(b, []byte("second change, a different length\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !wstWaitNotice(gotB, 3*time.Second) {
		t.Fatalf("editor B was not told of an outside change to %s within 3 s (150 polls) while editor A's file sat on a folder that does not answer: one hung look stops every watch in the process", filepath.Base(b))
	}
}

// Editor A's look panics and A's OnPanic is slow to return (a host that
// takes its time over a panic report). Editor B's notices must not wait for
// A's report: before this change the report ran on A's own watch goroutine.
func TestZZWstSlowPanicReportOfOneEditorStallsTheOther(t *testing.T) {
	hs, a, b := wstTwoEditors(t)
	const poll = 20 * time.Millisecond
	release := make(chan struct{})
	reported := make(chan struct{}, 1)
	edA := Local{Poll: poll, sys: hs, OnPanic: func(string, any, []byte) {
		select {
		case reported <- struct{}{}:
		default:
		}
		<-release
	}}
	edB := Local{Poll: poll, sys: hs, OnPanic: func(string, any, []byte) {}}

	cancelA, err := edA.Watch(a, func(Identity) {})
	if err != nil {
		t.Fatal(err)
	}
	gotB := make(chan Identity, 64)
	cancelB, err := edB.Watch(b, func(id Identity) {
		select {
		case gotB <- id:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		hs.mu.Lock()
		hs.panic = false
		hs.mu.Unlock()
		close(release)
		cancelA()
		cancelB()
	})

	hs.mu.Lock()
	hs.panic = true
	hs.mu.Unlock()
	select {
	case <-reported:
	case <-time.After(3 * time.Second):
		t.Fatal("premise: A's panic was never reported to A's OnPanic")
	}

	if err := os.WriteFile(b, []byte("changed while A's report is still running\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !wstWaitNotice(gotB, 3*time.Second) {
		t.Fatal("editor B was not told of an outside change within 3 s while editor A's OnPanic had not returned: one editor's panic report holds up every other editor's watch")
	}
}

// "Every open small file is re-hashed within (open docs x Poll)"
// (DECISIONS.md). Not while other documents close and open: a close of an
// entry before the cursor pulls the cursor back, a reopen appends at the
// end, so with one close and reopen per tick or more the cursor never
// wraps and the entries at the front are never swept. Here the victim is
// rewritten with the same stat (the case the sweep exists for) and is not
// noticed in 18 sweeps' time; it would not be for as long as the churn
// lasts (previewing through a file list, an agent opening and closing).
func TestZZWstLyingStatStarvedWhileOtherDocumentsCloseAndOpen(t *testing.T) {
	fs := newMemfs(volume{excl: true})
	const n = 7
	const victim = 3
	var paths [n]string
	for i := range n {
		paths[i] = fmt.Sprintf("/c%d.txt", i)
		fs.put(paths[i], fmt.Sprintf("old-%d", i), 0o644)
	}
	sm := newSyncMemSys(fs)
	poll := 10 * time.Millisecond
	l := Local{Poll: poll, sys: sm}
	got := make(chan Identity, 64)
	cancels := make([]func(), n)
	for i := range n {
		fn := func(Identity) {}
		if i == victim {
			fn = func(id Identity) {
				select {
				case got <- id:
				default:
				}
			}
		}
		c, err := l.Watch(paths[i], fn)
		if err != nil {
			t.Fatal(err)
		}
		cancels[i] = c
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		k := 0
		for {
			select {
			case <-stop:
				return
			default:
			}
			i := k % n
			k++
			if i == victim {
				continue
			}
			cancels[i]()
			c, err := l.Watch(paths[i], func(Identity) {})
			if err != nil {
				return
			}
			cancels[i] = c
			time.Sleep(poll / 3)
		}
	}()
	time.Sleep(5 * poll)
	sm.do(func(fs *memfs) { fs.writeInto(fs.get(paths[victim]), "NEW-3", true) })
	ok := false
	deadline := time.After(time.Duration(6*n) * poll * 3)
loop:
	for {
		select {
		case id := <-got:
			if id.Hashed {
				ok = true
				break loop
			}
		case <-deadline:
			break loop
		}
	}
	close(stop)
	wg.Wait()
	for _, c := range cancels {
		c()
	}
	if !ok {
		t.Fatalf("a same-stat rewrite was not noticed within %d sweeps while other documents closed and opened", 18)
	}
}
