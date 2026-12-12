// R109: followers of a refused/stuck save or read get the leader's outcome
// within a bound; nothing hangs.
package ui

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type zzNeon7BlockReadStore struct {
	filestore.Store
	mu       sync.Mutex
	blockCh  chan struct{}
	entered  chan struct{}
	blocking bool
}

func (b *zzNeon7BlockReadStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	b.mu.Lock()
	block := b.blocking
	ch := b.blockCh
	ent := b.entered
	if block {
		b.entered = nil
	}
	b.mu.Unlock()
	if block {
		if ent != nil {
			close(ent)
		}
		<-ch
	}
	return b.Store.Read(ctx, name)
}

// BIG: SaveDocs (used by SaveAll, Close modal, and embed.SaveAll) calls
// d.CheckDisk() BEFORE saveDoc applies ctx / SaveWait whenever d.Status() is
// SaveDiskChanged. d.CheckDisk() uses context.Background() with no timeout. If
// the store/volume stalls after a refused save (e.g. volume gone / hung share),
// SaveDocs hangs indefinitely past both ctx and SaveWait.
func TestZZNeon7R109SaveDocsHangsWhenCheckDiskBlocks(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r109Put(t, root, "zz.txt", "zz\n")
	r109Put(t, root, "dir/a.go", "base\n")

	bs := &zzNeon7BlockReadStore{Store: filestore.Local{Poll: 0}}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
	w, err := New(Config{
		Root:     root,
		Store:    bs,
		Font:     testFont(),
		Book:     book,
		Marks:    reviewdoc.NewMemStore(),
		Port:     agent,
		Strict:   true,
		SaveWait: 80 * time.Millisecond,
	}, "zz.txt")
	if err != nil {
		t.Fatal(err)
	}
	s := newSurface(t, w)

	tb := r109Edit(t, w, s, "dir/a.go", "MINE ")
	// Rename dir -> dir2 and attempt save -> refused, Status() == SaveDiskChanged.
	if err := os.Rename(filepath.Join(root, "dir"), filepath.Join(root, "dir2")); err != nil {
		t.Fatal(err)
	}
	r109Save(s, tb)
	r109Asked(t, w, tb, "dir/a.go", "MINE ")

	// Put dir back so placeForLook proceeds to Store.Read, and stall Read
	// (simulating a hung disk/volume).
	if err := os.Rename(filepath.Join(root, "dir2"), filepath.Join(root, "dir")); err != nil {
		t.Fatal(err)
	}
	unblock := make(chan struct{})
	entered := make(chan struct{})
	bs.mu.Lock()
	bs.blocking = true
	bs.blockCh = unblock
	bs.entered = entered
	bs.mu.Unlock()
	t.Cleanup(func() {
		bs.mu.Lock()
		bs.blocking = false
		bs.mu.Unlock()
		select {
		case <-unblock:
		default:
			close(unblock)
		}
		w.Close()
		book.Close()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	done := make(chan []FileResult, 1)
	go func() {
		done <- w.SaveDocs(ctx, []*view.Document{tb.doc})
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("premise: SaveDocs never entered CheckDisk Read")
	}

	select {
	case res := <-done:
		if len(res) != 1 || (res[0].Outcome != FileTimedOut && res[0].Outcome != FileRefused) {
			t.Fatalf("unexpected SaveDocs result: %+v", res)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("SaveDocs hung past both ctx (120ms) and SaveWait (80ms) inside unbounded d.CheckDisk()")
	}
}

// BIG: In a two-level follower chain f2 -> f1 -> f3 (constructed as in
// TestZZNeon5R108TwoLevelFollowerChainHangs), wanted(), drop(), and land()
// inspect only one level of followers (f3.followers) and ignore grandchildren
// (f1.followers = [f2]). If f3 and f1 drop their claims while f2 still wants
// the file, drop(f1) cancels f3's read and land() settles f2 with errUnwanted
// instead of delivering the tab.
func TestZZNeon7R109TwoLevelFollowerChainDropsGrandchildWhenMiddleDrops(t *testing.T) {
	t.Skip("manager ruling 2026-11-27: known-open in R109 (Neon round 7, race window / follower) — a middle follower's drop cancels the read a grandchild still wants")
	w, g, s := gatedLocalWorkspace(t, map[string]string{
		"a.go": "package a\n",
		"b.go": "package b\n",
		"c.go": "package c\n",
	})
	top := w.cfg.Root
	s.open("c.go")

	if err := os.Symlink("a.go", filepath.Join(top, "l1.go")); err != nil {
		t.Skip(err)
	}

	// 1. Open l1.go (-> a.go, open): f1 queued with f1.open = true.
	if err := w.Open(s.h, "l1.go", nil); err != nil {
		t.Fatal(err)
	}
	var f1 *flight
	waitCond(t, "f1 queued as open", func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		f1 = w.flights["l1.go"]
		return f1 != nil && f1.open
	})

	// 2. Replace l1.go with a file and symlink l2.go -> l1.go; open l2.go so
	// f2 attaches as a follower of f1.
	if err := os.Remove(filepath.Join(top, "l1.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(top, "l1.go"), []byte("package l1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("l1.go", filepath.Join(top, "l2.go")); err != nil {
		t.Fatal(err)
	}
	if err := w.Open(s.h, "l2.go", nil); err != nil {
		t.Fatal(err)
	}
	var f2 *flight
	waitCond(t, "f2 attached to f1.followers", func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		if f1 != nil && len(f1.followers) == 1 {
			f2 = f1.followers[0]
			return true
		}
		return false
	})

	// 3. Close a.go, retarget l1.go -> b.go, and start gated read of b.go (f3).
	if err := w.CloseFile(s.h, "a.go"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(top, "l1.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("b.go", filepath.Join(top, "l1.go")); err != nil {
		t.Fatal(err)
	}
	pB := filepath.Join(top, "b.go")
	gb := g.gate(pB)
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, pB)

	var f3 *flight
	w.mu.Lock()
	f3 = w.flights["b.go"]
	w.mu.Unlock()

	// 4. Frame makes land(f1) retry readFile(again=true), attaching f1 to f3:
	// two-level chain f2 -> f1 -> f3.
	s.frame()
	waitCond(t, "f1 attached to f3.followers", func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return f3 != nil && len(f3.followers) == 1
	})

	// 5. Drop f3's and f1's claims while f2 still wants the file.
	w.drop(f3, 0)
	w.drop(f1, 0)

	// 6. Release b.go's read and pump frames until f2 settles.
	close(gb)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.frame()
		if f2.settled() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !f2.settled() {
		t.Fatal("f2 never settled")
	}
	if f2.err != nil || f2.tab == nil {
		t.Fatalf("grandchild follower f2 was still wanted but failed with err=%v tab=%v", f2.err, f2.tab)
	}
}
