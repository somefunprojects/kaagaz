package front

import (
	"context"
	"os"
	"testing"
	"time"
)

// Attack (gopls-keep): if Handle.Release runs while a start is in flight and
// that start fails (or hits cap/elsewhere), Release's forget sees inflight > 0
// and bails out; release() no longer calls forget and tick() skips r.cl == nil,
// so the folder and repo records leak in fr.folders and fr.repos forever.
func TestZZGK_ReleaseDuringFailedStartLeaksForever(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = 50 * time.Millisecond
	fr := newHooked(t, o)
	root := newRepo(t)
	snap := snapOf(t, atCall(root).Path)
	h := fr.Handle(root, ModeGopls, nil)

	fk.set("holdinit", "")
	fk.set("failinit", "")
	done := make(chan error, 1)
	go func() {
		_, err := h.Definition(context.Background(), atCall(root), snap)
		done <- err
	}()
	waitFake(t, fk, "initialize", 1)

	h.Release()
	fk.unset("holdinit")
	if err := <-done; err == nil {
		t.Fatal("failed start unexpectedly succeeded")
	}

	idleOrphans(fr.Front)
	fr.tick()
	time.Sleep(100 * time.Millisecond)

	fr.mu.Lock()
	nf, nr := len(fr.folders), len(fr.repos)
	fr.mu.Unlock()
	if nf != 0 || nr != 0 {
		t.Fatalf("records leaked forever after Release during failed start: %d folders, %d repos", nf, nr)
	}
}

// Attack (gopls-keep): many worktrees of one repo opened and released within
// Idle stay in one gopls until the idle tick drops and forgets them all; across
// repos, Cap still bounds live gopls processes and evicted ones are forgotten.
func TestZZGK_WorktreesOpenedReleasedCapAndRecords(t *testing.T) {
	t.Run("same_repo_worktrees", func(t *testing.T) {
		fk := newFake(t)
		o := fk.options()
		o.Idle = time.Hour
		fr := newHooked(t, o)
		main := newRepo(t)
		n := 200
		if testing.Short() {
			n = 20
		}
		for i := range n {
			root := main
			if i > 0 {
				root = linkedWorktree(t, main)
			}
			h := fr.Handle(root, ModeGopls, nil)
			if _, err := h.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path)); err != nil {
				t.Fatalf("wt %d: %v", i, err)
			}
			h.Release()
		}
		if got := alive(fk); got != 1 {
			t.Fatalf("%d gopls for one repo, want 1", got)
		}
		idleOrphans(fr.Front)
		eventually(t, "gopls exits", func() bool { return alive(fk) == 0 })
		eventually(t, "all records forgotten", func() bool {
			fr.mu.Lock()
			defer fr.mu.Unlock()
			return len(fr.folders)+len(fr.repos) == 0
		})
	})

	t.Run("cap_evicts_released_repos", func(t *testing.T) {
		fk := newFake(t)
		o := fk.options()
		o.LockDir = realTemp(t)
		o.Cap = 3
		o.Idle = time.Hour
		fr := newHooked(t, o)
		most := watchAlive(fk)
		for i := range 5 {
			root := newRepo(t)
			h := fr.Handle(root, ModeGopls, nil)
			eventually(t, "repo answered under cap", func() bool {
				_, err := h.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path))
				return err == nil
			})
			h.Release()
			if i < 4 {
				time.Sleep(20 * time.Millisecond) // distinct mtimes for LRU
			}
		}
		if m := most(); m > 3 {
			t.Fatalf("exceeded cap 3: %d gopls alive", m)
		}
		idleOrphans(fr.Front)
		eventually(t, "all gopls exit", func() bool { return alive(fk) == 0 })
		eventually(t, "all records forgotten", func() bool {
			fr.mu.Lock()
			defer fr.mu.Unlock()
			return len(fr.folders)+len(fr.repos) == 0
		})
	})
}

// Attack (gopls-keep): a worktree is released (stays registered in gopls) and
// then deleted from disk. A lookup in another worktree of the same repo must
// still succeed, and the idle tick must drop and forget the deleted worktree
// cleanly without touching the live worktree.
func TestZZGK_DeletedWorktreeWhileRegistered(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = time.Hour
	fr := newHooked(t, o)
	main := newRepo(t)
	wt := linkedWorktree(t, main)

	h1 := fr.Handle(main, ModeGopls, nil)
	defer h1.Release()
	h2 := fr.Handle(wt, ModeGopls, nil)

	if _, err := h1.Definition(context.Background(), atCall(main), snapOf(t, atCall(main).Path)); err != nil {
		t.Fatal(err)
	}
	if _, err := h2.Definition(context.Background(), atCall(wt), snapOf(t, atCall(wt).Path)); err != nil {
		t.Fatal(err)
	}
	h2.Release()

	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}

	if _, err := h1.Definition(context.Background(), atCall(main), snapOf(t, atCall(main).Path)); err != nil {
		t.Fatalf("lookup in main after deleted wt: %v", err)
	}
	if n := len(fk.methods("start")); n != 1 {
		t.Fatalf("%d gopls starts, want 1", n)
	}

	idleOrphans(fr.Front)
	eventually(t, "deleted wt removed from gopls", func() bool { return removed(fk, wt) })
	eventually(t, "deleted wt record forgotten", func() bool {
		fr.mu.Lock()
		defer fr.mu.Unlock()
		return fr.folders[wt] == nil && fr.folders[main] != nil
	})
	if removed(fk, main) || alive(fk) != 1 {
		t.Fatalf("main disturbed: removed=%v alive=%d", removed(fk, main), alive(fk))
	}
	if _, err := h1.Definition(context.Background(), atCall(main), snapOf(t, atCall(main).Path)); err != nil {
		t.Fatalf("lookup in main after wt idle drop: %v", err)
	}
}
