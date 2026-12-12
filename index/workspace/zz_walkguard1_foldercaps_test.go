package workspace

import (
	"context"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// Folder mode Limits.Time must still bound the walk per entry: batching all
// file stats in a directory via statAll before checking timeUp lets a
// directory of slow (non-hung) stats blow past Limits.Time and then return
// zero files instead of the prefix reached within the time cap.
func TestZZWalkGuard1FolderTimeCapEnforcedDuringStats(t *testing.T) {
	t.Run("flat_dir_slow_stats", func(t *testing.T) {
		root := t.TempDir()
		for i := range 10 {
			put(t, filepath.Join(root, "f"+string(rune('0'+i))+".txt"), "x\n")
		}
		w, err := OpenFolder(root, Limits{Time: 100 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		hooks(t, func(op, rel string) {
			if op == "stat" {
				time.Sleep(25 * time.Millisecond) // well under IOTimeout, 250ms total > 100ms cap
			}
		}, nil)
		snap, err := w.Refresh(context.Background())
		if err != nil {
			t.Fatalf("Refresh: %v", err)
		}
		if snap.Skipped.Cut == "" {
			t.Fatalf("expected time cap cut, got Cut=%q with %d files", snap.Skipped.Cut, len(snap.Files))
		}
		if len(snap.Files) == 0 {
			t.Fatalf("returned 0 files (Cut=%q): statAll ran all stats before checking Limits.Time", snap.Skipped.Cut)
		}
	})

	t.Run("subdir_before_slow_sibling", func(t *testing.T) {
		root := t.TempDir()
		put(t, filepath.Join(root, "a", "x.txt"), "x\n")
		put(t, filepath.Join(root, "z.txt"), "z\n")
		w, err := OpenFolder(root, Limits{Time: 100 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		hooks(t, func(op, rel string) {
			if op == "stat" && rel == "z.txt" {
				time.Sleep(150 * time.Millisecond) // > Limits.Time, < IOTimeout
			}
		}, nil)
		snap, err := w.Refresh(context.Background())
		if err != nil {
			t.Fatalf("Refresh: %v", err)
		}
		if _, ok := snap.Files["a/x.txt"]; !ok {
			t.Fatalf("a/x.txt missing (files=%v, Cut=%q): statAll stat'ed z.txt before walking a/", snap.Paths(), snap.Skipped.Cut)
		}
	})
}

// Folder mode file and byte caps must stop the walk before stat'ing entries
// past the cap: statAll stats every regular file in the directory upfront, so
// a hung stat past the cap (or on a sibling after a subdirectory that already
// hit the cap) turns a valid cut snapshot into ErrTimeout.
func TestZZWalkGuard1FolderFileAndByteCapStopStats(t *testing.T) {
	runHung := func(t *testing.T, lim Limits, files map[string]string, hangRel string, wantPaths []string) {
		t.Helper()
		root := t.TempDir()
		for p, data := range files {
			put(t, filepath.Join(root, filepath.FromSlash(p)), data)
		}
		w, err := OpenFolder(root, lim)
		if err != nil {
			t.Fatal(err)
		}
		old := gitobj.IOTimeout
		gitobj.IOTimeout = 40 * time.Millisecond
		t.Cleanup(func() { gitobj.IOTimeout = old })

		release := make(chan struct{})
		var once sync.Once
		unblock := func() { once.Do(func() { close(release) }) }
		t.Cleanup(unblock)

		var held atomic.Bool
		hooks(t, func(op, rel string) {
			if op == "stat" && rel == hangRel && held.CompareAndSwap(false, true) {
				<-release
			}
		}, nil)

		snap, err := w.Refresh(context.Background())
		unblock()
		if err != nil {
			t.Fatalf("Refresh failed with %v; want valid cut snapshot with %v (entry %s is past the cap)", err, wantPaths, hangRel)
		}
		if !slices.Equal(snap.Paths(), wantPaths) || snap.Skipped.Cut == "" {
			t.Fatalf("got paths=%v cut=%q; want %v with non-empty Cut", snap.Paths(), snap.Skipped.Cut, wantPaths)
		}
	}

	t.Run("file_cap_hung_past_cap", func(t *testing.T) {
		files := map[string]string{}
		for i := range 8 {
			files["f"+string(rune('0'+i))+".txt"] = "x\n"
		}
		runHung(t, Limits{Files: 2}, files, "f5.txt", []string{"f0.txt", "f1.txt"})
	})

	t.Run("file_cap_subdir_before_hung_sibling", func(t *testing.T) {
		files := map[string]string{
			"a/f0.txt": "0\n",
			"a/f1.txt": "1\n",
			"a/f2.txt": "2\n",
			"z.txt":    "z\n",
		}
		runHung(t, Limits{Files: 2}, files, "z.txt", []string{"a/f0.txt", "a/f1.txt"})
	})

	t.Run("byte_cap_hung_past_cap", func(t *testing.T) {
		files := map[string]string{
			"f0.txt": "12345678",
			"f1.txt": "12345678",
			"f5.txt": "12345678",
		}
		runHung(t, Limits{Bytes: 10}, files, "f5.txt", []string{"f0.txt"})
	})
}
