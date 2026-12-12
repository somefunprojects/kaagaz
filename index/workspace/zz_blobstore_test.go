package workspace

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/internal/fixture"
)

func blobRepo(t *testing.T, dir string, files map[string]string) *Workspace {
	t.Helper()
	fixture.MainRepo(t, dir)
	fixture.Write(t, dir, files)
	fixture.Age(t, dir)
	w, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func mustRefresh(t *testing.T, w *Workspace) *Snapshot {
	t.Helper()
	s, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func content(t *testing.T, s *Snapshot, p string) []byte {
	t.Helper()
	c, ok := s.Content(p)
	if !ok {
		t.Fatalf("%s: no content", p)
	}
	return c
}

// Identical files in two worktrees are held once; a file changed in one
// changes nothing the other's snapshots (old or new) answer.
func TestBlobStoreSharedAndIsolated(t *testing.T) {
	tmp := t.TempDir()
	files := map[string]string{"a.go": "package a // shared\n", "b.go": "package b\n"}
	a := blobRepo(t, filepath.Join(tmp, "a"), files)
	b := blobRepo(t, filepath.Join(tmp, "b"), files)
	sa, sb := mustRefresh(t, a), mustRefresh(t, b)
	ca, cb := content(t, sa, "a.go"), content(t, sb, "a.go")
	if &ca[0] != &cb[0] {
		t.Fatal("identical content in two worktrees is held twice")
	}
	fixture.Write(t, filepath.Join(tmp, "a"), map[string]string{"a.go": "package a // changed\n"})
	fixture.Age(t, filepath.Join(tmp, "a"))
	sa2 := mustRefresh(t, a)
	sb2 := mustRefresh(t, b)
	if got := string(content(t, sa2, "a.go")); got != "package a // changed\n" {
		t.Fatalf("a after change: %q", got)
	}
	for _, s := range []*Snapshot{sa, sb, sb2} {
		if got := string(content(t, s, "a.go")); got != files["a.go"] {
			t.Fatalf("another snapshot's a.go became %q", got)
		}
	}
}

func storeHas(sum Blob) bool {
	store.mu.Lock()
	defer store.mu.Unlock()
	_, ok := store.m[sum]
	return ok
}

// An entry goes when no snapshot or workspace refers to it (what dropping an
// editor's index does at Sleep and Close); while one does, it stays.
func TestBlobStoreFreedWhenUnreferenced(t *testing.T) {
	tmp := t.TempDir()
	text := fmt.Sprintf("package once // %d\n", time.Now().UnixNano())
	sum := Blob(sha256.Sum256([]byte(text)))
	w1 := blobRepo(t, filepath.Join(tmp, "a"), map[string]string{"x.go": text})
	w2 := blobRepo(t, filepath.Join(tmp, "b"), map[string]string{"x.go": text})
	mustRefresh(t, w1)
	mustRefresh(t, w2)
	w1 = nil
	gone := func(wait time.Duration) bool {
		for end := time.Now().Add(wait); time.Now().Before(end); {
			runtime.GC()
			if !storeHas(sum) {
				return true
			}
			time.Sleep(10 * time.Millisecond)
		}
		return false
	}
	if gone(200 * time.Millisecond) { // a few GC cycles
		t.Fatal("entry dropped while another workspace still holds it")
	}
	runtime.KeepAlive(w2)
	w2 = nil
	if !gone(3 * time.Second) { // ends as soon as the entry goes
		t.Fatal("entry still in the store after every workspace was dropped")
	}
}

// Workspaces indexing the same files at once, and dropping while others
// read (run with -race).
func TestBlobStoreConcurrent(t *testing.T) {
	tmp := t.TempDir()
	files := map[string]string{}
	for i := range 40 {
		files[fmt.Sprintf("f%d.go", i)] = fmt.Sprintf("package f // %d\n", i)
	}
	const n = 6
	var ws [n]*Workspace
	for i := range n {
		ws[i] = blobRepo(t, filepath.Join(tmp, fmt.Sprint(i)), files)
	}
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func(w *Workspace, drop bool) {
			defer wg.Done()
			for range 10 {
				s, err := w.Refresh(context.Background())
				if err != nil {
					t.Error(err)
					return
				}
				for p, want := range files {
					if c, ok := s.Content(p); !ok || string(c) != want {
						t.Errorf("%s: %q", p, c)
					}
				}
				if drop {
					w, s = nil, nil
					runtime.GC()
					w = blobRepoNoAge(t, filepath.Join(tmp, fmt.Sprint(0)))
				}
			}
		}(ws[i], i%2 == 0)
	}
	wg.Wait()
}

func blobRepoNoAge(t *testing.T, dir string) *Workspace {
	w, err := Open(context.Background(), dir)
	if err != nil {
		t.Error(err)
	}
	return w
}
