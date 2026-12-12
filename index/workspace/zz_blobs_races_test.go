package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

// TestBlobsSimultaneousHashAndIntern releases many workspaces at a barrier to
// hash and intern identical files (tiny, empty, and large) at the same instant.
func TestBlobsSimultaneousHashAndIntern(t *testing.T) {
	tmp := t.TempDir()
	large := string(bytes.Repeat([]byte("line of shared text\n"), 8000))
	files := map[string]string{
		"empty.txt": "",
		"tiny.go":   "package tiny\nconst V = 1\n",
		"large.txt": large,
	}
	const n = 8
	ws := make([]*Workspace, n)
	for i := range n {
		ws[i] = blobRepo(t, filepath.Join(tmp, fmt.Sprintf("w%d", i)), files)
	}

	ready := make(chan struct{})
	snaps := make([]*Snapshot, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-ready
			snaps[i], errs[i] = ws[i].Refresh(context.Background())
		}(i)
	}
	close(ready)
	wg.Wait()

	for i := range n {
		if errs[i] != nil {
			t.Fatalf("w[%d].Refresh: %v", i, errs[i])
		}
	}
	for _, p := range []string{"tiny.go", "large.txt"} {
		base, ok := snaps[0].Content(p)
		if !ok || string(base) != files[p] {
			t.Fatalf("snaps[0].Content(%q): ok=%v len=%d", p, ok, len(base))
		}
		basePtr := unsafe.SliceData(base)
		for i := 1; i < n; i++ {
			got, ok := snaps[i].Content(p)
			if !ok || string(got) != files[p] {
				t.Fatalf("snaps[%d].Content(%q): ok=%v len=%d", i, p, ok, len(got))
			}
			if unsafe.SliceData(got) != basePtr {
				t.Fatalf("snaps[%d].Content(%q) did not share backing slice with snaps[0]", i, p)
			}
		}
	}
	for i := range n {
		got, ok := snaps[i].Content("empty.txt")
		if !ok || len(got) != 0 {
			t.Fatalf("snaps[%d].Content(empty.txt): ok=%v len=%d", i, ok, len(got))
		}
		if snaps[i].Files["empty.txt"] != Blob(sha256.Sum256(nil)) {
			t.Fatalf("snaps[%d] wrong empty hash: %x", i, snaps[i].Files["empty.txt"])
		}
	}
}

// TestBlobsCloseWhileOtherReads drops one workspace and forces GC repeatedly
// while another workspace concurrently reads and refreshes the same blob.
func TestBlobsCloseWhileOtherReads(t *testing.T) {
	tmp := t.TempDir()
	text := fmt.Sprintf("package shared // %d\n", time.Now().UnixNano())
	sum := Blob(sha256.Sum256([]byte(text)))

	w1 := blobRepo(t, filepath.Join(tmp, "w1"), map[string]string{"a.go": text})
	w2 := blobRepo(t, filepath.Join(tmp, "w2"), map[string]string{"a.go": text})
	s1 := mustRefresh(t, w1)
	s2 := mustRefresh(t, w2)

	if len(s1.Files) != 1 || len(s2.Files) != 1 {
		t.Fatalf("unexpected file count: %d / %d", len(s1.Files), len(s2.Files))
	}

	var done atomic.Bool
	var wg sync.WaitGroup
	// Concurrent readers on s2 and refreshes on w2.
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !done.Load() {
				got, ok := s2.Content("a.go")
				if !ok || string(got) != text {
					t.Errorf("s2.Content(a.go) during w1 close: ok=%v got=%q", ok, got)
					return
				}
				if !storeHas(sum) {
					t.Errorf("store dropped blob while s2 still holds it")
					return
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for !done.Load() {
			s, err := w2.Refresh(context.Background())
			if err != nil {
				t.Errorf("w2.Refresh: %v", err)
				return
			}
			if got, ok := s.Content("a.go"); !ok || string(got) != text {
				t.Errorf("w2 fresh Content: ok=%v got=%q", ok, got)
				return
			}
		}
	}()

	// Drop w1 and s1, and hammer GC while w2/s2 continue reading.
	w1 = nil
	s1 = nil
	for range 15 {
		runtime.GC()
		time.Sleep(5 * time.Millisecond)
	}
	done.Store(true)
	wg.Wait()

	runtime.KeepAlive(w2)
	runtime.KeepAlive(s2)
	w2 = nil
	s2 = nil

	freed := false
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		runtime.GC()
		if !storeHas(sum) {
			freed = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !freed {
		t.Fatal("blob remained in store after both workspaces and snapshots were dropped")
	}
}

// TestBlobsHashCollisionFallback verifies intern checks full bytes outside the
// store lock and keeps a simulated hash collision unshared and uncorrupted.
func TestBlobsHashCollisionFallback(t *testing.T) {
	sum := Blob(sha256.Sum256([]byte("collision-key-" + t.Name())))
	dataA := []byte("alpha-content")
	dataB := []byte("bravo-content")

	a := intern(sum, dataA)
	b := intern(sum, dataB)
	if string(a.b) != string(dataA) {
		t.Fatalf("first blob corrupted: %q", a.b)
	}
	if string(b.b) != string(dataB) {
		t.Fatalf("colliding blob returned wrong bytes: %q", b.b)
	}
	if a == b {
		t.Fatal("colliding blobs shared the same *blob")
	}
	runtime.KeepAlive(a)
	runtime.KeepAlive(b)
	a, b = nil, nil
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		runtime.GC()
		if !storeHas(sum) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("colliding key remained in store after release")
}

// TestBlobsLockNotHeldAcrossDiskOrHash verifies R101: store.mu is not held
// while a workspace walks the disk, reads files, or hashes bytes.
func TestBlobsLockNotHeldAcrossDiskOrHash(t *testing.T) {
	tmp := t.TempDir()
	w1 := blobRepo(t, filepath.Join(tmp, "w1"), map[string]string{"a.go": "package a\n"})
	w2 := blobRepo(t, filepath.Join(tmp, "w2"), map[string]string{"b.go": "package b\n"})

	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	prev := testTouch
	testTouch = func(op, rel string) {
		if prev != nil {
			prev(op, rel)
		}
		if op == "stat" && rel == "a.go" {
			once.Do(func() {
				close(entered)
				<-release
			})
		}
	}
	defer func() { testTouch = prev }()

	done1 := make(chan error, 1)
	go func() {
		_, err := w1.Refresh(context.Background())
		done1 <- err
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("w1 never reached stat hook")
	}

	// While w1 is paused mid-walk before read+hash, store.mu must be free and
	// w2.Refresh must complete without blocking on w1.
	if !store.mu.TryLock() {
		close(release)
		t.Fatal("store.mu was held during workspace disk walk")
	}
	store.mu.Unlock()

	done2 := make(chan error, 1)
	go func() {
		_, err := w2.Refresh(context.Background())
		done2 <- err
	}()
	select {
	case err := <-done2:
		if err != nil {
			close(release)
			t.Fatalf("w2.Refresh while w1 stalled: %v", err)
		}
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("w2.Refresh blocked while w1 was stalled in disk walk")
	}

	close(release)
	if err := <-done1; err != nil {
		t.Fatalf("w1.Refresh: %v", err)
	}
}
