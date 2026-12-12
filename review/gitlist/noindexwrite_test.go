package gitlist

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// indexState is what a person's git would notice of .git/index: which
// file it is, its size, its mtime and its bytes.
type indexState struct {
	ino   uint64
	size  int64
	mtime time.Time
	body  []byte
}

func readIndexState(t *testing.T, path string) indexState {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return indexState{ino: fi.Sys().(*syscall.Stat_t).Ino, size: fi.Size(), mtime: fi.ModTime(), body: body}
}

func (a indexState) diff(b indexState) string {
	switch {
	case a.ino != b.ino:
		return fmt.Sprintf("replaced (inode %d → %d)", a.ino, b.ino)
	case a.size != b.size:
		return fmt.Sprintf("size %d → %d", a.size, b.size)
	case !a.mtime.Equal(b.mtime):
		return fmt.Sprintf("mtime %v → %v", a.mtime, b.mtime)
	case !bytes.Equal(a.body, b.body):
		return "bytes changed"
	}
	return ""
}

// touchedRepo is a repository of n committed files, every one touched
// after the commit: the same bytes with a newer mtime, so the index's
// stat data is stale for all of them (what a build, a formatter that
// changes nothing, or `touch` leaves).
func touchedRepo(t *testing.T, n int) (dir, index string) {
	t.Helper()
	dir = newRepo(t)
	for i := range n {
		write(t, dir, fmt.Sprintf("d%02d/f%04d.txt", i%50, i), fmt.Sprintf("line %d\n", i))
	}
	commitAll(t, dir)
	later := time.Now().Add(2 * time.Second)
	for i := range n {
		p := filepath.Join(dir, fmt.Sprintf("d%02d/f%04d.txt", i%50, i))
		if err := os.Chtimes(p, later, later); err != nil {
			t.Fatal(err)
		}
	}
	return dir, filepath.Join(dir, ".git", "index")
}

// A list leaves the person's index alone: with stale stat data on every
// tracked file, .git/index is not written or replaced, and index.lock
// never appears while the list runs (an agent's `git commit` in that
// window would fail with "index.lock exists"). The real git, no lock
// taken by the test first.
func TestListLeavesIndexAlone(t *testing.T) {
	dir, index := touchedRepo(t, 2000)
	write(t, dir, "d00/f0000.txt", "changed\n")
	before := readIndexState(t, index)
	lock := index + ".lock"

	var seen atomic.Bool
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := os.Lstat(lock); err == nil {
				seen.Store(true)
			}
		}
	}()
	l, err := New(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	res, err := l.List(context.Background(), "")
	close(stop)
	<-done
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 1 || res.Rows[0].Path != "d00/f0000.txt" {
		t.Fatalf("rows: %d, first %+v", len(res.Rows), res.Rows[:min(1, len(res.Rows))])
	}
	if d := before.diff(readIndexState(t, index)); d != "" {
		t.Errorf(".git/index was written by the list: %s", d)
	}
	if seen.Load() {
		t.Error("index.lock appeared while the list ran")
	}
	if _, err := os.Lstat(lock); err == nil {
		t.Error("index.lock left behind")
	}
}
