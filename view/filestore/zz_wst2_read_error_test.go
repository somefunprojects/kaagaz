package filestore

import (
	"crypto/sha256"
	"fmt"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// wst2Sys is a memfs disk whose opens of one file can be made to fail for a
// while (the process is out of descriptors, a disk error that passes), and
// which counts the looks at that file (Fstatat by its name).
type wst2Sys struct {
	*syncMemSys
	base  string
	fail  atomic.Bool
	stats atomic.Int64
	hook  func() // called on each OpenDir, before the disk is asked
}

func (s *wst2Sys) OpenDir(p string) (int, error) {
	if s.hook != nil {
		s.hook()
	}
	return s.syncMemSys.OpenDir(p)
}

func (s *wst2Sys) Fstatat(dirfd int, name string) (stat, error) {
	if name == s.base {
		s.stats.Add(1)
	}
	return s.syncMemSys.Fstatat(dirfd, name)
}

func (s *wst2Sys) Openat(dirfd int, name string, how openHow, perm uint32) (int, error) {
	if name == s.base && s.fail.Load() {
		return -1, syscall.EMFILE
	}
	return s.syncMemSys.Openat(dirfd, name, how, perm)
}

// wst2Park opens n other documents (their own disk, a poll of an hour): they
// only count as live watches.
func wst2Park(t *testing.T, n int) {
	t.Helper()
	fs := newMemfs(volume{excl: true})
	for i := range n {
		fs.put(fmt.Sprintf("/p%d.txt", i), "p", 0o644)
	}
	l := Local{Poll: time.Hour, sys: newSyncMemSys(fs)}
	for i := range n {
		cancel, err := l.Watch(fmt.Sprintf("/p%d.txt", i), func(Identity) {})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(cancel)
	}
}

// A read error. On editor every tick read the file again, so a read that
// failed once (out of descriptors, a disk error that passed) was followed on
// the next tick by the notice that carries the content's hash. Now the look
// that failed leaves a stat-only Identity as "last", and every later tick
// finds the stat equal to it and returns it without reading: the file is not
// read again until this watch's sweep, liveWatches ticks later (600 open
// documents at a poll of one second: ten minutes). The document's own look
// at the first notice failed for the same reason, so until the sweep it does
// not know the file changed.
func TestZZWst2ReadErrorIsNotRetriedUntilTheSweep(t *testing.T) {
	wst2Park(t, 600)
	fs := newMemfs(volume{excl: true})
	n := fs.put("/v.txt", "old", 0o644)
	hs := &wst2Sys{syncMemSys: newSyncMemSys(fs), base: "v.txt"}
	l := Local{Poll: 2 * time.Millisecond, sys: hs}

	var mu sync.Mutex
	var got []Identity
	cancel, err := l.Watch("/v.txt", func(id Identity) {
		mu.Lock()
		got = append(got, id)
		mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	seen := func(ok func(Identity) bool) bool {
		mu.Lock()
		defer mu.Unlock()
		for _, id := range got {
			if ok(id) {
				return true
			}
		}
		return false
	}
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatalf("premise: %s", what)
			}
			time.Sleep(time.Millisecond)
		}
	}

	// The file changes (its stat too) while it cannot be opened.
	hs.fail.Store(true)
	text := "a new and longer text"
	hs.do(func(fs *memfs) { fs.writeInto(n, text, false) })
	waitFor("no notice of the change at all", func() bool {
		return seen(func(id Identity) bool { return id.Exists && id.Size == int64(len(text)) })
	})
	if seen(func(id Identity) bool { return id.Hashed && id.Size == int64(len(text)) }) {
		t.Fatal("premise: the read was meant to fail")
	}

	// The error passes. Twenty more stats of the file (editor read on the next tick).
	hs.fail.Store(false)
	from := hs.stats.Load()
	want := Hash(sha256.Sum256([]byte(text)))
	hashed := func() bool {
		return seen(func(id Identity) bool { return id.Hashed && id.Hash == want })
	}
	waitFor("the watch stopped looking", func() bool { return hashed() || hs.stats.Load()-from >= 20 })
	time.Sleep(20 * time.Millisecond) // a notice in flight
	if !hashed() {
		t.Fatalf("after a read that failed once, %d more stats of the file (unchanged) and it was not read again: no notice with the new content's hash (editor read it on the next tick)", hs.stats.Load()-from)
	}
}
