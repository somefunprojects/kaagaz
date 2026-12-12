package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// A directory's file stats run in one guarded batch (gitobj.GuardEach), and
// a subdirectory is opened and listed in one guarded call. These are the
// protections the per-call guards gave, kept per directory.

// walkPair is a worktree and a folder, each holding a/f0..f9.txt and
// b/x.txt.
func walkPair(t *testing.T) []struct {
	name, root string
	w          *Workspace
} {
	t.Helper()
	files := map[string]string{"b/x.txt": "x\n"}
	for i := 0; i < 10; i++ {
		files[fmt.Sprintf("a/f%d.txt", i)] = fmt.Sprintf("%d\n", i)
	}
	wtRoot := filepath.Join(t.TempDir(), "wt")
	fixture.MainRepo(t, wtRoot)
	fixture.Write(t, wtRoot, files)
	wt, err := Open(context.Background(), wtRoot)
	if err != nil {
		t.Fatal(err)
	}
	folderRoot := t.TempDir()
	for p, data := range files {
		put(t, filepath.Join(folderRoot, filepath.FromSlash(p)), data)
	}
	folder, err := OpenFolder(folderRoot, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	return []struct {
		name, root string
		w          *Workspace
	}{{"worktree", wtRoot, wt}, {"folder", folderRoot, folder}}
}

// hooks sets testHold and testTouch for one test.
func hooks(t *testing.T, hold, tch func(op, rel string)) {
	testHold, testTouch = hold, tch
	t.Cleanup(func() { testHold, testTouch = nil, nil })
}

// A stat that hangs on one file mid-directory ends the walk with
// ErrTimeout within the time limit of that one stat; the walk goes no
// further, the last snapshot stands, and the next walk, run while the
// abandoned batch is still stuck, is whole and right.
func TestWalkGuardHungStat(t *testing.T) {
	for _, tc := range walkPair(t) {
		t.Run(tc.name, func(t *testing.T) {
			snap1 := refreshed(t, tc.w)
			old := gitobj.IOTimeout
			gitobj.IOTimeout = 40 * time.Millisecond
			t.Cleanup(func() { gitobj.IOTimeout = old })
			release := make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			t.Cleanup(unblock)
			var held atomic.Bool
			var heldAt atomic.Int64 // when a/f4.txt's stat began to hang
			var touchedB, returned atomic.Bool
			hooks(t, func(op, rel string) {
				if op == "stat" && rel == "a/f4.txt" && held.CompareAndSwap(false, true) {
					heldAt.Store(time.Now().UnixNano())
					<-release
				}
			}, func(op, rel string) {
				if !strings.HasPrefix(rel, "b") {
					return
				}
				// A folder's walk is serial: it never reaches b. A worktree's
				// walks b beside a (pwalk.go): a call on b may start while a
				// hangs, none after a's give-up (its time limit after the hang
				// began, 20 ms of slack) or once Refresh has returned.
				at := heldAt.Load()
				late := at != 0 && time.Since(time.Unix(0, at)) > gitobj.IOTimeout+20*time.Millisecond
				if tc.name == "folder" || late || returned.Load() {
					touchedB.Store(true)
				}
			})
			start := time.Now()
			_, err := tc.w.Refresh(context.Background())
			returned.Store(true)
			took := time.Since(start)
			time.Sleep(20 * time.Millisecond) // a call started after the give-up would touch b by now
			if !errors.Is(err, gitobj.ErrTimeout) {
				t.Fatalf("Refresh: %v, want ErrTimeout", err)
			}
			if took > 2*time.Second {
				t.Fatalf("gave up after %v, want about %v", took, gitobj.IOTimeout)
			}
			if touchedB.Load() {
				t.Fatal("the walk went on to b after the time-out in a")
			}
			if tc.w.Last() != snap1 {
				t.Fatal("a timed-out walk replaced the last snapshot")
			}
			// The abandoned batch is still stuck: a new walk runs beside it.
			put(t, filepath.Join(tc.root, "a", "f4.txt"), "four\n")
			snap2 := refreshed(t, tc.w)
			unblock()
			if c, ok := snap2.Content("a/f4.txt"); !ok || string(c) != "four\n" {
				t.Fatalf("a/f4.txt after the time-out: %q, %v", c, ok)
			}
			if len(snap2.Files) != 11 || snap2.Skipped.Unreadable != 0 {
				t.Fatalf("%d files, %d unreadable; want 11, 0", len(snap2.Files), snap2.Skipped.Unreadable)
			}
		})
	}
}

// A context cancelled while a directory's stats run ends the walk with the
// context's error at once, not after the time limit.
func TestWalkGuardCancelMidDirectory(t *testing.T) {
	for _, tc := range walkPair(t) {
		t.Run(tc.name, func(t *testing.T) {
			refreshed(t, tc.w)
			release := make(chan struct{})
			defer close(release)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var held atomic.Bool
			hooks(t, func(op, rel string) {
				if op == "stat" && rel == "a/f4.txt" && held.CompareAndSwap(false, true) {
					cancel()
					<-release
				}
			}, nil)
			start := time.Now()
			_, err := tc.w.Refresh(ctx)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Refresh: %v, want context.Canceled", err)
			}
			if took := time.Since(start); took > 2*time.Second {
				t.Fatalf("took %v", took)
			}
		})
	}
}

// One guard over a directory does not make its stats share one time limit:
// a directory whose stats each take a while, longer in all than the limit,
// is walked whole.
func TestWalkGuardSlowStatsKeepTheirOwnLimit(t *testing.T) {
	for _, tc := range walkPair(t) {
		t.Run(tc.name, func(t *testing.T) {
			old := gitobj.IOTimeout
			gitobj.IOTimeout = 30 * time.Millisecond
			t.Cleanup(func() { gitobj.IOTimeout = old })
			hooks(t, func(op, rel string) {
				if op == "stat" && strings.HasPrefix(rel, "a/") {
					time.Sleep(10 * time.Millisecond) // ten of them: 100 ms in all
				}
			}, nil)
			s := refreshed(t, tc.w)
			if len(s.Files) != 11 || s.Skipped.Unreadable != 0 {
				t.Fatalf("%d files, %d unreadable; want 11, 0", len(s.Files), s.Skipped.Unreadable)
			}
		})
	}
}

// A panic inside a directory's batch marks git object reads dead (R100):
// the walk does not crash, and every later guarded call says ErrDead.
func TestWalkGuardPanicInBatch(t *testing.T) {
	for _, tc := range walkPair(t) {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(gitobj.Revive)
			hooks(t, func(op, rel string) {
				if op == "stat" && rel == "a/f4.txt" {
					panic("a stat bug")
				}
			}, nil)
			s, err := tc.w.Refresh(context.Background())
			if err == nil && s.Skipped.Unreadable == 0 {
				t.Fatalf("Refresh after a panic in a stat: no error, nothing unreadable")
			}
			if _, err := gitobj.GuardValue(nil, func() (int, error) { return 0, nil }); !errors.Is(err, gitobj.ErrDead) {
				t.Fatalf("after the panic: %v, want ErrDead", err)
			}
		})
	}
}

// A directory swapped for a symlink after a file before it was stat'ed (in
// a worktree, its parent's batch) and before it is opened is refused, not
// followed: nothing outside the root is listed.
func TestWalkGuardDirectorySwappedForSymlink(t *testing.T) {
	outside := t.TempDir()
	put(t, filepath.Join(outside, "secret.txt"), "s\n")
	for _, tc := range walkPair(t) {
		t.Run(tc.name, func(t *testing.T) {
			put(t, filepath.Join(tc.root, "c", "d", "in.txt"), "in\n")
			put(t, filepath.Join(tc.root, "c", "a.txt"), "a\n")
			var once sync.Once
			swapped := make(chan struct{})
			hooks(t, nil, func(op, rel string) {
				if op == "open" && rel == "c/d" {
					// A worktree's walk may reach d's open beside c's stats: it
					// waits for the swap, so the open always meets the symlink.
					select {
					case <-swapped:
					case <-time.After(5 * time.Second):
						t.Error("c/a.txt was not stat'ed before c/d's open")
					}
				}
				if op == "stat" && rel == "c/a.txt" { // before d is opened
					once.Do(func() {
						defer close(swapped)
						d := filepath.Join(tc.root, "c", "d")
						if err := os.RemoveAll(d); err != nil {
							t.Error(err)
						}
						if err := os.Symlink(outside, d); err != nil {
							t.Error(err)
						}
					})
				}
			})
			s := refreshed(t, tc.w)
			for p := range s.Files {
				if strings.HasPrefix(p, "c/d/") {
					t.Fatalf("listed %s through a swapped-in symlink", p)
				}
			}
			if _, ok := s.Files["c/a.txt"]; !ok {
				t.Fatal("c/a.txt missing")
			}
			if s.Skipped.Unreadable != 1 { // d's open met the symlink and refused it
				t.Fatalf("unreadable %d, want 1 (c/d)", s.Skipped.Unreadable)
			}
		})
	}
}
