package front

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

// Promise 3 with stock gopls (not in -short): a worktree dropped as a
// folder while another stays, then asked again, answers whole; when the
// last folder goes, the gopls this test started (its pid recorded) exits.
func TestH4RealGoplsDropAndReadd(t *testing.T) {
	bin := realGopls(t)
	main := realTemp(t)
	write(t, filepath.Join(main, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(main, "go.mod"), "module example.com/lib\n\ngo 1.21\n")
	write(t, filepath.Join(main, "lib.go"), srcLib)
	write(t, filepath.Join(main, "use.go"), srcUse)
	wt := linkedWorktree(t, main)
	if err := os.Remove(filepath.Join(wt, "a.go")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(wt, "lib.go"), srcLib)
	write(t, filepath.Join(wt, "use.go"), srcUse)
	h := newHooked(t, Options{Binary: bin, Idle: 2 * time.Second})
	refs := func(root string) int {
		t.Helper()
		at := lookup.Loc{Path: filepath.Join(root, "use.go"), Line: 3, Col: 9}
		ans, err := h.References(context.Background(), at, snapOf(t, at.Path))
		if err != nil {
			t.Fatal(err)
		}
		return len(ans.Locs)
	}
	if n := refs(main); n != 3 {
		t.Fatalf("main: %d refs, want 3", n)
	}
	h.mu.Lock()
	r := h.folders[main].r
	h.mu.Unlock()
	r.mu.Lock()
	pid := r.cl.PID()
	r.mu.Unlock()
	end := time.Now().Add(3 * time.Second)
	for time.Now().Before(end) { // main idles out, wt stays
		if n := refs(wt); n != 3 {
			t.Fatalf("wt: %d refs, want 3", n)
		}
		time.Sleep(200 * time.Millisecond)
	}
	h.mu.Lock()
	f := h.folders[main]
	h.mu.Unlock()
	r.mu.Lock()
	in := f.in
	r.mu.Unlock()
	if in {
		t.Fatal("main was not dropped")
	}
	if n := refs(main); n != 3 {
		t.Fatalf("main after its drop: %d refs, want 3", n)
	}
	wait(t, h.stop, "idle")
	eventually(t, "gopls exits", func() bool { return syscall.Kill(pid, 0) != nil })
}
