package filestore

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// syncMemSys wraps memsys with a mutex so concurrent Watch goroutines and test
// mutations are race-free under -race, and records Pread calls by inode.
type syncMemSys struct {
	mu    sync.Mutex
	m     *memsys
	reads []uint64 // inodes read by Pread (at offset 0)
}

func newSyncMemSys(fs *memfs) *syncMemSys {
	return &syncMemSys{m: newMemsys(fs)}
}

func (s *syncMemSys) do(fn func(fs *memfs)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s.m.fs)
}

func (s *syncMemSys) takeReads() []uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]uint64(nil), s.reads...)
	s.reads = s.reads[:0]
	return out
}

func (s *syncMemSys) OpenDir(path string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.OpenDir(path)
}
func (s *syncMemSys) OpenDirat(dirfd int, name string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.OpenDirat(dirfd, name)
}
func (s *syncMemSys) Fstatfs(fd int) (volume, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Fstatfs(fd)
}
func (s *syncMemSys) Fstatat(dirfd int, name string) (stat, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Fstatat(dirfd, name)
}
func (s *syncMemSys) Readlinkat(dirfd int, name string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Readlinkat(dirfd, name)
}
func (s *syncMemSys) Faccessat(dirfd int, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Faccessat(dirfd, name)
}
func (s *syncMemSys) Openat(dirfd int, name string, how openHow, perm uint32) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Openat(dirfd, name, how, perm)
}
func (s *syncMemSys) Fstat(fd int) (stat, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Fstat(fd)
}
func (s *syncMemSys) Pread(fd int, p []byte, off int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if off == 0 {
		if st, err := s.m.Fstat(fd); err == nil {
			s.reads = append(s.reads, st.ino)
		}
	}
	return s.m.Pread(fd, p, off)
}
func (s *syncMemSys) Pwrite(fd int, p []byte, off int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Pwrite(fd, p, off)
}
func (s *syncMemSys) Ftruncate(fd int, size int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Ftruncate(fd, size)
}
func (s *syncMemSys) Fchmod(fd int, mode uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Fchmod(fd, mode)
}
func (s *syncMemSys) Fchgrp(fd int, gid uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Fchgrp(fd, gid)
}
func (s *syncMemSys) Xattrs(fd int) (map[string][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Xattrs(fd)
}
func (s *syncMemSys) SetAttrs(fd int, x map[string][]byte, flags uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.SetAttrs(fd, x, flags)
}
func (s *syncMemSys) Unprotect(fd int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Unprotect(fd)
}
func (s *syncMemSys) TryLock(fd int, shared bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.TryLock(fd, shared)
}
func (s *syncMemSys) Cloneat(srcfd, dirfd int, to string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Cloneat(srcfd, dirfd, to)
}
func (s *syncMemSys) Renameat(dirfd int, from, to string, how renameHow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Renameat(dirfd, from, to, how)
}
func (s *syncMemSys) Unlinkat(dirfd int, name string, is stat) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Unlinkat(dirfd, name, is)
}
func (s *syncMemSys) ReadDirNames(dirfd int, prefix string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.ReadDirNames(dirfd, prefix)
}
func (s *syncMemSys) Spelling(dirfd int, name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Spelling(dirfd, name)
}
func (s *syncMemSys) FullSync(fd int) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.FullSync(fd)
}
func (s *syncMemSys) Close(fd int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Close(fd)
}
func (s *syncMemSys) Euid() uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Euid()
}
func (s *syncMemSys) Rand() uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Rand()
}

func waitHash(t *testing.T, ch <-chan Identity, want Hash, timeout time.Duration) time.Duration {
	t.Helper()
	start := time.Now()
	deadline := time.After(timeout)
	for {
		select {
		case id := <-ch:
			if id.Exists && id.Hashed && id.Hash == want {
				return time.Since(start)
			}
		case <-deadline:
			t.Fatalf("timed out after %v waiting for hash %x", timeout, want[:4])
		}
	}
}

// Fast path: when stat changes, an outside write is noticed within one tick
// even when many other open docs make a full slow sweep much longer.
func TestWatchStatFastPathNotifiesWithinOneTick(t *testing.T) {
	dir := t.TempDir()
	const nIdle = 30
	poll := 25 * time.Millisecond
	l := Local{Poll: poll}

	for i := range nIdle {
		p := filepath.Join(dir, fmt.Sprintf("idle_%02d.txt", i))
		if err := os.WriteFile(p, []byte("idle content\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cancel, err := l.Watch(p, func(Identity) {})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(cancel)
	}

	target := filepath.Join(dir, "target.txt")
	if err := os.WriteFile(target, []byte("before\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ch := make(chan Identity, 16)
	cancel, err := l.Watch(target, func(id Identity) {
		select {
		case ch <- id:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cancel)

	after := []byte("after-longer\n")
	if err := os.WriteFile(target, after, 0o644); err != nil {
		t.Fatal(err)
	}
	dt := waitHash(t, ch, sha256.Sum256(after), 2*time.Second)
	t.Logf("fast-path stat-changed notice with %d docs (poll=%v, sweep=%v): %v", nIdle+1, poll, time.Duration(nIdle+1)*poll, dt)
	// A full sweep of 31 docs at 25ms is 775ms; fast path must notice well before a sweep.
	if dt > 300*time.Millisecond {
		t.Errorf("stat-changed write took %v (expected ~1 tick %v, far below sweep %v)", dt, poll, time.Duration(nIdle+1)*poll)
	}
}

// Same-size rewrite with mtime restored via os.Chtimes on real disk:
// POSIX forbids an unprivileged user process from setting ctime back, so
// os.Chtimes advances ctime and the watcher's ctime check catches it on the
// fast path. See TestWatchSlowSweepLyingStatDeterministic and
// TestWatchSlowSweepLyingStatMmap for honest same-ctime lying-stat tests.
func TestWatchSameSizeChtimesNotice(t *testing.T) {
	dir := t.TempDir()
	poll := 20 * time.Millisecond
	l := Local{Poll: poll}
	target := filepath.Join(dir, "chtimes.txt")
	if err := os.WriteFile(target, []byte("alpha"), 0o644); err != nil {
		t.Fatal(err)
	}
	stBefore, err := l.Stat(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}

	ch := make(chan Identity, 16)
	cancel, err := l.Watch(target, func(id Identity) {
		select {
		case ch <- id:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cancel)

	time.Sleep(10 * time.Millisecond)
	after := []byte("omega")
	if err := os.WriteFile(target, after, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(target, stBefore.ModTime, stBefore.ModTime); err != nil {
		t.Fatal(err)
	}
	stAfter, err := l.Stat(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("os.Chtimes: mtimeSame=%v ctimeSame=%v sizeSame=%v inoSame=%v",
		stBefore.ModTime.Equal(stAfter.ModTime),
		stBefore.ChangeTime.Equal(stAfter.ChangeTime),
		stBefore.Size == stAfter.Size,
		stBefore.Ino == stAfter.Ino)

	dt := waitHash(t, ch, sha256.Sum256(after), 2*time.Second)
	t.Logf("same-size + os.Chtimes notice: %v", dt)
}

// Slow sweep on memsys: a true lying stat (identical dev, ino, size, mtime,
// ctime, mode, nlink) is never caught by statMatches, yet is still caught
// within one round-robin sweep (N * poll), while idle docs are not read on
// non-sweep ticks.
func TestWatchSlowSweepLyingStatDeterministic(t *testing.T) {
	fs := newMemfs(volume{excl: true})
	const nDocs = 5
	var paths [nDocs]string
	var inos [nDocs]uint64
	for i := range nDocs {
		paths[i] = fmt.Sprintf("/f%d.txt", i)
		inos[i] = fs.put(paths[i], fmt.Sprintf("old-%d", i), 0o644).ino
	}
	sm := newSyncMemSys(fs)
	poll := 15 * time.Millisecond
	l := Local{Poll: poll, sys: sm}

	var chs [nDocs]chan Identity
	for i := range nDocs {
		chs[i] = make(chan Identity, 16)
		c := chs[i]
		cancel, err := l.Watch(paths[i], func(id Identity) {
			select {
			case c <- id:
			default:
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(cancel)
	}

	// Drain startup reads, then check idle sweep rate.
	sm.takeReads()
	time.Sleep(time.Duration(nDocs+1) * poll)
	idleReads := sm.takeReads()
	// At 1 file/tick for ~(nDocs+1) ticks we expect far fewer than nDocs*(nDocs+1) reads.
	if len(idleReads) == 0 {
		t.Fatal("expected slow sweep to read idle files round-robin, got 0 reads")
	}
	if len(idleReads) > nDocs*3 {
		t.Errorf("idle reads = %d over ~%d ticks with %d docs (expected ~1/tick, not every doc every tick)", len(idleReads), nDocs+1, nDocs)
	}

	// Perform a true blind rewrite (same size, same mtime, same ctime, same inode).
	targetIdx := 3
	stBefore, err := l.Stat(context.Background(), paths[targetIdx])
	if err != nil {
		t.Fatal(err)
	}
	newText := "NEW-3"
	sm.do(func(fs *memfs) {
		fs.writeInto(fs.get(paths[targetIdx]), newText, true)
	})
	stAfter, err := l.Stat(context.Background(), paths[targetIdx])
	if err != nil {
		t.Fatal(err)
	}
	if !statMatches(stBefore, stAfter) {
		t.Fatalf("premise failed: blind write changed stat: before=%+v after=%+v", stBefore, stAfter)
	}

	dt := waitHash(t, chs[targetIdx], sha256.Sum256([]byte(newText)), 2*time.Second)
	t.Logf("memsys lying-stat (identical mtime+ctime) notice across %d docs (poll=%v, sweep=%v): %v",
		nDocs, poll, time.Duration(nDocs)*poll, dt)
}

// Neighbour: file replaced by rename (new inode, same size and mtime).
func TestWatchNeighbourRenameReplaceSameSizeAndMtime(t *testing.T) {
	dir := t.TempDir()
	poll := 20 * time.Millisecond
	l := Local{Poll: poll}

	for i := range 20 {
		p := filepath.Join(dir, fmt.Sprintf("idle_%02d.txt", i))
		if err := os.WriteFile(p, []byte("idle"), 0o644); err != nil {
			t.Fatal(err)
		}
		cancel, err := l.Watch(p, func(Identity) {})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(cancel)
	}

	p := filepath.Join(dir, "target.txt")
	if err := os.WriteFile(p, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	stBefore, err := l.Stat(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}

	ch := make(chan Identity, 16)
	cancel, err := l.Watch(p, func(id Identity) {
		select {
		case ch <- id:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cancel)

	tmp := filepath.Join(dir, "replacement.tmp")
	if err := os.WriteFile(tmp, []byte("world"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(tmp, stBefore.ModTime, stBefore.ModTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, p); err != nil {
		t.Fatal(err)
	}
	stAfter, err := l.Stat(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if stAfter.Ino == stBefore.Ino || stAfter.Size != stBefore.Size || !stAfter.ModTime.Equal(stBefore.ModTime) {
		t.Fatalf("premise: want new ino, same size & mtime; before=%+v after=%+v", stBefore, stAfter)
	}

	dt := waitHash(t, ch, sha256.Sum256([]byte("world")), 2*time.Second)
	t.Logf("rename-replace (new ino, same size & mtime) notice: %v", dt)
	if dt > 250*time.Millisecond {
		t.Errorf("rename-replace took %v; expected fast-path 1 tick (%v)", dt, poll)
	}
}

// Neighbour: file deleted and recreated (both across ticks and back-to-back).
func TestWatchNeighbourDeleteAndRecreate(t *testing.T) {
	dir := t.TempDir()
	poll := 15 * time.Millisecond
	l := Local{Poll: poll}
	p := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(p, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	ch := make(chan Identity, 32)
	cancel, err := l.Watch(p, func(id Identity) {
		select {
		case ch <- id:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cancel)

	// (a) Delete, observe absence, recreate.
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(2 * time.Second)
	for {
		select {
		case id := <-ch:
			if !id.Exists {
				goto recreated
			}
		case <-deadline:
			t.Fatal("never noticed deletion")
		}
	}
recreated:
	if err := os.WriteFile(p, []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitHash(t, ch, sha256.Sum256([]byte("v2")), 2*time.Second)

	// (b) Delete and recreate back-to-back (same size).
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("v3"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitHash(t, ch, sha256.Sum256([]byte("v3")), 2*time.Second)
}

// Neighbour: symlink swapped at the path (to another file, to dangling, back,
// and between two hard links of the same inode).
func TestWatchNeighbourSymlinkSwap(t *testing.T) {
	dir := t.TempDir()
	poll := 15 * time.Millisecond
	l := Local{Poll: poll}

	a := filepath.Join(dir, "a.txt")
	b := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(a, []byte("aaa"), 0o644); err != nil {
		t.Fatal(err)
	}
	stA, err := l.Stat(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("bbb"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(b, stA.ModTime, stA.ModTime); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "cur")
	if err := os.Symlink(a, link); err != nil {
		t.Fatal(err)
	}

	ch := make(chan Identity, 32)
	cancel, err := l.Watch(link, func(id Identity) {
		select {
		case ch <- id:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cancel)

	swap := func(target string) {
		tmp := filepath.Join(dir, "cur.tmp")
		_ = os.Remove(tmp)
		if err := os.Symlink(target, tmp); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, link); err != nil {
			t.Fatal(err)
		}
	}

	// Swap link -> b (same size and mtime, different inode).
	swap(b)
	waitHash(t, ch, sha256.Sum256([]byte("bbb")), 2*time.Second)

	// Swap link -> dangling target.
	swap(filepath.Join(dir, "missing.txt"))
	deadline := time.After(2 * time.Second)
	for {
		select {
		case id := <-ch:
			if !id.Exists {
				goto backToA
			}
		case <-deadline:
			t.Fatal("never noticed dangling symlink swap")
		}
	}
backToA:
	swap(a)
	waitHash(t, ch, sha256.Sum256([]byte("aaa")), 2*time.Second)

	// Swap link between two hard links to the same inode: slow sweep notices Entry change.
	h2 := filepath.Join(dir, "a_hard2.txt")
	if err := os.Link(a, h2); err != nil {
		t.Fatal(err)
	}
	// Drain any nlink/ctime notice from os.Link first.
	waitHash(t, ch, sha256.Sum256([]byte("aaa")), 2*time.Second)
	swap(h2)
	deadline2 := time.After(2 * time.Second)
	for {
		select {
		case id := <-ch:
			if id.Exists && id.Entry.Name == "a_hard2.txt" {
				return
			}
		case <-deadline2:
			t.Fatal("never noticed symlink swap between two hard links to the same inode")
		}
	}
}

// Neighbour: closing documents mid-sweep must neither skip a remaining
// document nor starve its slow sweep.
func TestWatchNeighbourCloseMidSweepCursor(t *testing.T) {
	fs := newMemfs(volume{excl: true})
	const n = 5
	var paths [n]string
	for i := range n {
		paths[i] = fmt.Sprintf("/c%d.txt", i)
		fs.put(paths[i], fmt.Sprintf("body-%d", i), 0o644)
	}
	sm := newSyncMemSys(fs)
	poll := 10 * time.Millisecond
	l := Local{Poll: poll, sys: sm}

	var chs [n]chan Identity
	var cancels [n]func()
	for i := range n {
		chs[i] = make(chan Identity, 16)
		ch := chs[i]
		c, err := l.Watch(paths[i], func(id Identity) {
			select {
			case ch <- id:
			default:
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		cancels[i] = c
	}
	t.Cleanup(func() {
		for _, c := range cancels {
			if c != nil {
				c()
			}
		}
	})

	// Close three docs mid-sweep; the two remaining docs must both catch blind
	// (same-stat) rewrites without being skipped or repeating forever.
	cancels[0]()
	cancels[0] = nil
	cancels[2]()
	cancels[2] = nil
	cancels[4]()
	cancels[4] = nil

	sm.do(func(fs *memfs) {
		fs.writeInto(fs.get(paths[1]), "NEW1-1", true)
		fs.writeInto(fs.get(paths[3]), "NEW3-3", true)
	})
	waitHash(t, chs[1], sha256.Sum256([]byte("NEW1-1")), 2*time.Second)
	waitHash(t, chs[3], sha256.Sum256([]byte("NEW3-3")), 2*time.Second)
}

// Neighbour: 0 open docs returns liveWatches to baseline cleanly, and a
// subsequent Watch starts fresh.
func TestWatchNeighbourZeroOpenDocs(t *testing.T) {
	dir := t.TempDir()
	poll := 17 * time.Millisecond
	l := Local{Poll: poll}
	before := liveWatches.Load()

	var cancels []func()
	for i := range 3 {
		p := filepath.Join(dir, fmt.Sprintf("z%d.txt", i))
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		c, err := l.Watch(p, func(Identity) {})
		if err != nil {
			t.Fatal(err)
		}
		cancels = append(cancels, c)
	}
	if got := liveWatches.Load(); got != before+3 {
		t.Fatalf("liveWatches = %d, want %d", got, before+3)
	}

	for _, c := range cancels {
		c()
		c() // idempotent cancel must not double-decrement
	}
	if got := liveWatches.Load(); got != before {
		t.Fatalf("liveWatches after closing all = %d, want %d", got, before)
	}

	// Opening a new doc afterwards works cleanly.
	p := filepath.Join(dir, "fresh.txt")
	if err := os.WriteFile(p, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	ch := make(chan Identity, 8)
	c, err := l.Watch(p, func(id Identity) {
		select {
		case ch <- id:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c)
	if err := os.WriteFile(p, []byte("two-new"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitHash(t, ch, sha256.Sum256([]byte("two-new")), 2*time.Second)
}

// Neighbour: a file over 1 MiB (smallFile) is never read/hashed by Watch (on
// fast path or slow sweep), matching the existing look contract; stat changes
// still notify with hints only, and shrinking <= 1 MiB resumes hashing.
func TestWatchNeighbourLargeFileOver1MiB(t *testing.T) {
	fs := newMemfs(volume{excl: true})
	big := strings.Repeat("a", smallFile+1024)
	n := fs.put("/big.bin", big, 0o644)
	sm := newSyncMemSys(fs)
	poll := 10 * time.Millisecond
	l := Local{Poll: poll, sys: sm}

	ch := make(chan Identity, 16)
	cancel, err := l.Watch("/big.bin", func(id Identity) {
		select {
		case ch <- id:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cancel)

	// Wait several full sweeps: Watch must never Pread a >1 MiB file.
	time.Sleep(8 * poll)
	if reads := sm.takeReads(); len(reads) != 0 {
		t.Fatalf("Watch read a >1 MiB file %d times (want 0)", len(reads))
	}

	// Stat change on >1 MiB file notifies with Hashed == false and new Size.
	sm.do(func(fs *memfs) {
		fs.writeInto(n, big+"x", false)
	})
	deadline := time.After(2 * time.Second)
	for {
		select {
		case id := <-ch:
			if id.Size == int64(len(big)+1) {
				if id.Hashed {
					t.Fatalf("expected >1 MiB file notification to have Hashed=false, got true")
				}
				goto shrunk
			}
		case <-deadline:
			t.Fatal("never noticed size change on >1 MiB file")
		}
	}
shrunk:
	if reads := sm.takeReads(); len(reads) != 0 {
		t.Fatalf("Watch read a >1 MiB file after stat change (%d reads, want 0)", len(reads))
	}

	// Shrink to <= 1 MiB: Watch now hashes it.
	small := "now small"
	sm.do(func(fs *memfs) {
		fs.writeInto(n, small, false)
	})
	waitHash(t, ch, sha256.Sum256([]byte(small)), 2*time.Second)
}

// Verify the StatPath fast path matches resolve+Fstatat across edge cases.
func TestLocalStatPathParity(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	l := Local{}

	reg := filepath.Join(dir, "reg.txt")
	if err := os.WriteFile(reg, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(reg, link); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(dir, "dangling")
	if err := os.Symlink(filepath.Join(dir, "nope"), dangling); err != nil {
		t.Fatal(err)
	}
	loopA := filepath.Join(dir, "loopA")
	loopB := filepath.Join(dir, "loopB")
	if err := os.Symlink(loopB, loopA); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(loopA, loopB); err != nil {
		t.Fatal(err)
	}

	if id, err := l.Stat(ctx, reg); err != nil || !id.Exists || id.Size != 5 || id.Hashed {
		t.Fatalf("Stat(reg) = %+v, %v", id, err)
	}
	if id, err := l.Stat(ctx, link); err != nil || !id.Exists || id.Size != 5 {
		t.Fatalf("Stat(link) = %+v, %v", id, err)
	}
	if id, err := l.Stat(ctx, filepath.Join(dir, "missing")); err != nil || id.Exists {
		t.Fatalf("Stat(missing) = %+v, %v", id, err)
	}
	if id, err := l.Stat(ctx, filepath.Join(dir, "nodir", "f")); err != nil || id.Exists {
		t.Fatalf("Stat(nodir/f) = %+v, %v", id, err)
	}
	if id, err := l.Stat(ctx, dangling); err != nil || id.Exists {
		t.Fatalf("Stat(dangling) = %+v, %v", id, err)
	}
	if _, err := l.Stat(ctx, dir); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("Stat(dir) = %v, want ErrNotRegular", err)
	}
	if _, err := l.Stat(ctx, filepath.Join(dir, "missing")+"/"); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("Stat(missing/) = %v, want ErrNotRegular", err)
	}
	if _, err := l.Stat(ctx, filepath.Join(dir, "nodir", "..")); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("Stat(nodir/..) = %v, want ErrNotRegular", err)
	}
	if _, err := l.Stat(ctx, loopA); !errors.Is(err, syscall.ELOOP) {
		t.Fatalf("Stat(loop) = %v, want ELOOP", err)
	}
	if _, err := l.Stat(ctx, reg+"\x00x"); !errors.Is(err, syscall.EINVAL) {
		t.Fatalf("Stat(nul) = %v, want EINVAL", err)
	}
}
