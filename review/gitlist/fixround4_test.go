package gitlist

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// 1: NFD and case together: a folder renamed from "Café" (NFD,
// upper case) to "café" (NFC, lower) on a disk that ignores both is one
// rename, and no phantom file no longer tracked.
func TestNameKeyNFDAndCase(t *testing.T) {
	dir := newRepo(t)
	git(t, dir, "config", "core.precomposeunicode", "false")
	old := "Café/X.txt"
	write(t, dir, old, strings.Repeat("line\n", 10))
	commitAll(t, dir)
	if _, err := os.Lstat(filepath.Join(dir, "café", "x.txt")); err != nil {
		t.Skip("the disk tells case or normalization apart")
	}
	git(t, dir, "config", "core.ignorecase", "true")
	git(t, dir, "config", "core.precomposeunicode", "true")
	// Rename on disk to lower case NFC, then let git see it.
	os.Rename(filepath.Join(dir, "Café"), filepath.Join(dir, "café"))
	os.Rename(filepath.Join(dir, "café", "X.txt"), filepath.Join(dir, "café", "x.txt"))
	git(t, dir, "-c", "core.precomposeunicode=false", "update-index", "--force-remove", "--", old)
	git(t, dir, "add", "-A")
	_, res := list(t, dir, Options{})
	if len(res.Rows) != 1 || res.Rows[0].Status != Renamed || res.Rows[0].NoLongerTracked() {
		for _, r := range res.Rows {
			t.Logf("%q %v old %q nlt %v", r.Path, r.Status, r.OldPath, r.NoLongerTracked())
		}
		t.Logf("index: %q", git(t, dir, "ls-files", "-z"))
		t.Fatalf("%d rows", len(res.Rows))
	}
}

// 2: a FIFO at a deleted path, directly and under a symlinked parent:
// deleted, counted from the base, never opened (the List would block on
// an open), no note.
func TestFIFOAtDeletedPath(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "p.txt", "a\nb\n")
	write(t, dir, "s/q.txt", "c\n")
	write(t, dir, "keep", "k\n")
	commitAll(t, dir)
	git(t, dir, "rm", "-q", "--cached", "p.txt", "s/q.txt")
	os.Remove(filepath.Join(dir, "p.txt"))
	if err := syscall.Mkfifo(filepath.Join(dir, "p.txt"), 0o644); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	os.RemoveAll(filepath.Join(dir, "s"))
	other := filepath.Join(dir, "other")
	os.Mkdir(other, 0o755)
	syscall.Mkfifo(filepath.Join(other, "q.txt"), 0o644)
	os.Symlink("other", filepath.Join(dir, "s"))
	done := make(chan *Result, 1)
	go func() { _, res := list(t, dir, Options{Timeout: 5 * time.Second}); done <- res }()
	select {
	case res := <-done:
		for p, n := range map[string]int{"p.txt": 2, "s/q.txt": 1} {
			if r := rowOf(res, p); r == nil || r.Status != Deleted || r.NoLongerTracked() || !r.Counted || r.Deleted != n {
				t.Errorf("%s: %+v", p, r)
			}
		}
		if len(res.Notes) != 0 {
			t.Errorf("notes %q", res.Notes)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("List blocked (a FIFO was opened?)")
	}
}

// 3: a partial clone of 2000 changed files, half their base blobs
// missing: the 1000 local ones are counted, the rest are not; few git
// calls, whatever the number missing.
func TestPartialCloneHalfMissing2k(t *testing.T) {
	src := newRepo(t)
	const n = 2000
	for i := range n {
		write(t, src, fmt.Sprintf("d%02d/f%04d.txt", i%20, i), fmt.Sprintf("a%d\nb\n", i)) // a blob each
	}
	commitAll(t, src)
	git(t, src, "tag", "base")
	git(t, src, "config", "uploadpack.allowFilter", "true")
	d := filepath.Join(t.TempDir(), "c")
	git(t, src, "clone", "-q", "--filter=blob:none", "--no-checkout", "file://"+src, d)
	// The local half of the base blobs, written in one call (fetching them
	// one by one would leave a thousand small packs, which slows every
	// object lookup in git; a test of git's pack scan, not of ours).
	blobs := t.TempDir()
	var list strings.Builder
	for i := 0; i < n; i += 2 {
		p := filepath.Join(blobs, fmt.Sprint(i))
		os.WriteFile(p, []byte(fmt.Sprintf("a%d\nb\n", i)), 0o644)
		list.WriteString(p + "\n")
	}
	cmd := execGit(d, "hash-object", "-w", "--stdin-paths")
	cmd.Stdin = strings.NewReader(list.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("hash-object: %v %s", err, out)
	}
	for i := range n {
		write(t, d, fmt.Sprintf("d%02d/f%04d.txt", i%20, i), fmt.Sprintf("a%d\nb\nc\n", i))
	}
	git(t, d, "add", "-A")
	var calls atomic.Int32
	l, err := New(context.Background(), d, Options{started: func(string, int) { calls.Add(1) }})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	before := calls.Load()
	t0 := time.Now()
	res, err := l.List(context.Background(), "base")
	took := time.Since(t0)
	if err != nil {
		t.Fatal(err)
	}
	counted := 0
	for i := range n {
		r := rowOf(res, fmt.Sprintf("d%02d/f%04d.txt", i%20, i))
		if r == nil {
			t.Fatalf("f%04d: no row", i)
		}
		if r.Counted != (i%2 == 0) || r.Counted && r.Added != 1 {
			t.Fatalf("f%04d (base blob local %v): %+v", i, i%2 == 0, r)
		}
		if r.Counted {
			counted++
		}
	}
	t.Logf("%d rows, %d counted, %d git calls, %v; calls %v", len(res.Rows), counted, calls.Load()-before, took.Round(time.Millisecond), res.Calls)
	if c := calls.Load() - before; c > 16 {
		t.Errorf("%d git calls", c)
	}
}
