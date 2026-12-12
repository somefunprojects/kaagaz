package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// TestZZSegvListingCancelDoesNotRaceClose guards against (*walker).listing
// calling ReadDir on a caller-owned *os.File while GuardValue abandons the
// goroutine on context cancellation and the caller immediately closes the
// descriptor (sub.Close in list/dir, or defer root.Close in Refresh).
// On Darwin, concurrent File.Close and File.ReadDir races on file.dirinfo
// (closedir / dir=0 vs readdir_r) and causes SIGSEGV.
func TestZZSegvListingCancelDoesNotRaceClose(t *testing.T) {
	wtRoot := filepath.Join(t.TempDir(), "wt")
	fixture.MainRepo(t, wtRoot)
	files := map[string]string{}
	for i := range 250 {
		files[fmt.Sprintf("sub/f%03d.txt", i)] = "x\n"
	}
	fixture.Write(t, wtRoot, files)

	wt, err := Open(context.Background(), wtRoot)
	if err != nil {
		t.Fatal(err)
	}

	folderRoot := t.TempDir()
	for i := range 250 {
		put(t, filepath.Join(folderRoot, "sub", fmt.Sprintf("f%03d.txt", i)), "x\n")
	}
	folder, err := OpenFolder(folderRoot, Limits{})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		w    *Workspace
		op   string
		rel  string
	}{
		{"worktree/sub/readdir", wt, "readdir", "sub"},
		{"worktree/root/readdir", wt, "readdir", ""},
		{"worktree/sub/open", wt, "open", "sub"},
		{"worktree/sub/stat", wt, "stat", "sub/f000.txt"},
		{"worktree/sub/read", wt, "read", "sub/f000.txt"},
		{"folder/sub/readdir", folder, "readdir", "sub"},
		{"folder/root/readdir", folder, "readdir", ""},
	}

	defer func() { testTouch = nil }()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for i := range 16 {
				ctx, cancel := context.WithCancel(context.Background())
				delay := time.Duration(i%8) * 10 * time.Microsecond
				testTouch = func(op, rel string) {
					if op == tc.op && rel == tc.rel {
						if delay == 0 {
							cancel()
						} else {
							time.AfterFunc(delay, cancel)
						}
					}
				}
				_, _ = tc.w.Refresh(ctx)
				testTouch = nil
				cancel()
			}
		})
	}
}

// TestZZSegvReadOnlyFolderStillLists verifies that a folder with read-only
// permission (0o444, no search/x bit) can still be listed inside GuardValue
// via dupDir rather than failing openat(d, ".") with EACCES.
func TestZZSegvReadOnlyFolderStillLists(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores 0o444 directory permissions")
	}

	makeRO := func(base string) {
		t.Helper()
		roEmpty := filepath.Join(base, "ro_empty")
		if err := os.MkdirAll(roEmpty, 0o755); err != nil {
			t.Fatal(err)
		}
		roNested := filepath.Join(base, "ro_nested")
		put(t, filepath.Join(roNested, ".git", "HEAD"), "ref: refs/heads/main\n")
		if err := os.Chmod(roEmpty, 0o444); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(roEmpty, 0o755) })
		if err := os.Chmod(roNested, 0o444); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(roNested, 0o755) })
	}

	wtRoot := filepath.Join(t.TempDir(), "wt")
	fixture.MainRepo(t, wtRoot)
	fixture.Write(t, wtRoot, map[string]string{"ok.txt": "x\n"})
	makeRO(wtRoot)
	wt, err := Open(context.Background(), wtRoot)
	if err != nil {
		t.Fatal(err)
	}

	folderRoot := t.TempDir()
	put(t, filepath.Join(folderRoot, "ok.txt"), "x\n")
	makeRO(folderRoot)
	folder, err := OpenFolder(folderRoot, Limits{})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		w    *Workspace
	}{
		{"worktree", wt},
		{"folder", folder},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snap, err := tc.w.Refresh(context.Background())
			if err != nil {
				t.Fatalf("Refresh: %v", err)
			}
			if snap.Skipped.Unreadable != 0 {
				t.Fatalf("Skipped.Unreadable = %d, want 0 (0o444 dir should list)", snap.Skipped.Unreadable)
			}
			if !slices.Contains(snap.Skipped.NestedRoots, "ro_nested") {
				t.Fatalf("NestedRoots = %v, want ro_nested (0o444 dir entries must be read)", snap.Skipped.NestedRoots)
			}
			if _, ok := snap.Content("ok.txt"); !ok {
				t.Fatalf("missing ok.txt from snapshot")
			}
		})
	}
}

// TestZZSegvTimeoutStopsWalkAndNextRefreshStartsFresh verifies that a single
// gitobj.ErrTimeout stops the walk (rather than counting Unreadable and
// continuing for up to the 10-minute budget) and that the next Refresh starts
// with a fresh budget.
func TestZZSegvTimeoutStopsWalkAndNextRefreshStartsFresh(t *testing.T) {
	wtRoot := filepath.Join(t.TempDir(), "wt")
	fixture.MainRepo(t, wtRoot)
	fixture.Write(t, wtRoot, map[string]string{
		"a/one.txt": "1\n",
		"b/two.txt": "2\n",
	})
	wt, err := Open(context.Background(), wtRoot)
	if err != nil {
		t.Fatal(err)
	}

	folderRoot := t.TempDir()
	put(t, filepath.Join(folderRoot, "a", "one.txt"), "1\n")
	put(t, filepath.Join(folderRoot, "b", "two.txt"), "2\n")
	folder, err := OpenFolder(folderRoot, Limits{})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		root string
		w    *Workspace
	}{
		{"worktree", wtRoot, wt},
		{"folder", folderRoot, folder},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snap1, err := tc.w.Refresh(context.Background())
			if err != nil {
				t.Fatalf("initial Refresh: %v", err)
			}

			origTimeout := gitobj.IOTimeout
			gitobj.IOTimeout = 15 * time.Millisecond
			t.Cleanup(func() { gitobj.IOTimeout = origTimeout })

			release := make(chan struct{})
			holdDone := make(chan struct{})
			var releaseOnce, heldOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			t.Cleanup(unblock)

			var touchedB, returned atomic.Bool
			var heldAt atomic.Int64 // when a's listing began to hang
			testTouch = func(op, rel string) {
				if rel != "b" {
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
			}
			testHold = func(op, rel string) {
				if op == "readdir" && rel == "a" {
					heldOnce.Do(func() {
						heldAt.Store(time.Now().UnixNano())
						defer close(holdDone)
						<-release
					})
				}
			}
			t.Cleanup(func() {
				testTouch = nil
				testHold = nil
			})

			_, err = tc.w.Refresh(context.Background())
			returned.Store(true)
			time.Sleep(20 * time.Millisecond) // a call started after the give-up would touch b by now
			testTouch = nil
			testHold = nil
			unblock()
			gitobj.IOTimeout = origTimeout

			if !errors.Is(err, gitobj.ErrTimeout) {
				t.Fatalf("Refresh err = %v, want gitobj.ErrTimeout", err)
			}
			if touchedB.Load() {
				t.Fatalf("walk continued to directory b after ErrTimeout on directory a")
			}
			if tc.w.Last() != snap1 {
				t.Fatalf("w.Last() changed after timed-out Refresh")
			}

			put(t, filepath.Join(tc.root, "c", "three.txt"), "3\n")
			snap2, err := tc.w.Refresh(context.Background())
			if err != nil {
				t.Fatalf("fresh Refresh after timeout failed: %v", err)
			}
			if _, ok := snap2.Content("c/three.txt"); !ok {
				t.Fatalf("fresh Refresh missing c/three.txt")
			}
		})
	}
}
