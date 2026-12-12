// Promise B (R108): nothing hangs; followers go one level only, no chains.
package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func waitCond(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// A flight f1 that already has a follower f2 can itself become a follower of
// another flight f3 when f1 retries after its initially-open tab closes (land ->
// readFile(..., again=true)). That creates a two-level follower chain
// f2 -> f1 -> f3. When f3 lands, land only settles f3.followers (f1) and never
// settles f1.followers (f2), so f2 hangs forever.
func TestZZNeon5R108TwoLevelFollowerChainHangs(t *testing.T) {
	w, g, s := gatedLocalWorkspace(t, map[string]string{
		"a.go": "package a\n",
		"b.go": "package b\n",
		"c.go": "package c\n",
	})
	top := w.cfg.Root
	s.open("c.go") // keep a second tab open so a.go can be closed

	if err := os.Symlink("a.go", filepath.Join(top, "l1.go")); err != nil {
		t.Skip(err)
	}

	// 1. Open l1.go (-> a.go, already open): f1 resolves to "a.go", sets
	// f1.open = true, and queues land(h, f1) without running a frame yet.
	// w.flights["l1.go"] == f1 and f1.leader == nil.
	if err := w.Open(s.h, "l1.go", nil); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "f1 queued as open", func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		f1 := w.flights["l1.go"]
		return f1 != nil && f1.open
	})

	// 2. Replace l1.go with a real file and create l2.go -> l1.go.
	// Open l2.go on the UI goroutine: f2 starts under "l2.go", resolves to
	// "l1.go", sees w.flights["l1.go"] == f1 (unsettled, leader == nil), and
	// attaches to f1.followers!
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
		f1 := w.flights["l1.go"]
		if f1 != nil && len(f1.followers) == 1 {
			f2 = f1.followers[0]
			return true
		}
		return false
	})

	// 3. Close a.go (before f1 lands), retarget l1.go -> b.go, and start
	// reading b.go gated as f3.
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

	// 4. Run frame so land(h, f1) sees w.tabs["a.go"] == nil && f1.open == true
	// and retries readFile(f1, again=true). f1 now resolves l1.go -> b.go and
	// attaches to f3.followers, creating a two-level chain f2 -> f1 -> f3!
	s.frame()
	waitCond(t, "f1 attached to f3.followers", func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		f3 := w.flights["b.go"]
		return f3 != nil && len(f3.followers) == 1
	})

	// 5. Release b.go's read and let f3 land.
	close(gb)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.frame()
		if f2.settled() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("follower f2 (l2.go) hung forever in two-level follower chain f2 -> f1 -> f3: f2.settled=%v msg=%q", f2.settled(), w.Message())
}

// Closing the workspace while a follower flight f2 is attached to leader f1
// calls discard(f1, errClosed), which settles f1 but never settles f1.followers.
// f2.done is never closed, so any waiter on f2 hangs forever.
func TestZZNeon5R108CloseWithFollowerNeverSettlesFollower(t *testing.T) {
	w, g, s := gatedLocalWorkspace(t, map[string]string{
		"a.go":    "package a\n",
		"real.go": "package real\n",
	})
	top := w.cfg.Root
	if err := os.Symlink("real.go", filepath.Join(top, "link.go")); err != nil {
		t.Skip(err)
	}

	pReal := filepath.Join(top, "real.go")
	gr := g.gate(pReal)
	if err := w.Open(s.h, "real.go", nil); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, pReal)

	if err := w.Open(s.h, "link.go", nil); err != nil {
		t.Fatal(err)
	}
	var f2 *flight
	waitCond(t, "link.go attached as follower", func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		f := w.flights["real.go"]
		if f != nil && len(f.followers) == 1 {
			f2 = f.followers[0]
			return true
		}
		return false
	})

	// Close the workspace and unblock real.go's read.
	w.Close()
	close(gr)

	select {
	case <-f2.done:
	case <-time.After(2 * time.Second):
		t.Fatalf("follower f2 (link.go) hung forever after Workspace.Close discarded its leader without settling followers")
	}
}
