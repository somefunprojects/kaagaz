package front

// Round 2 of t3/open-after-crash, cure (1): stopRepo's stop-now branch
// ranges over r.folders to tell every folder "stopped". r.folders is
// documented "under Front.mu", and route appends to it holding Front.mu
// only (no r.mu). The loop reads it holding r.mu only, where tell clones it
// under Front.mu first. A route of another worktree of the same repository
// (any first question there) racing a StopNow is a data race on the slice
// header. Seen only under -race (go test -race -run
// TestZZStopNowAllR2LoopReadsFoldersWithoutFrontLock); without it the test
// passes.

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// r2Worktree adds a linked worktree of main named name.
func r2Worktree(t *testing.T, main, name string) string {
	t.Helper()
	root := realTemp(t)
	gd := filepath.Join(main, ".git", "worktrees", name)
	write(t, filepath.Join(gd, "HEAD"), "ref: refs/heads/"+name+"\n")
	write(t, filepath.Join(gd, "commondir"), "../..\n")
	write(t, filepath.Join(gd, "gitdir"), filepath.Join(root, ".git")+"\n")
	write(t, filepath.Join(root, ".git"), "gitdir: "+gd+"\n")
	write(t, filepath.Join(root, "go.mod"), "module example.com/a\n\ngo 1.21\n")
	write(t, filepath.Join(root, "a.go"), srcA)
	return root
}

// The schedule: the test holds r.mu, so StopNow (S) has looked up its
// folder under Front.mu and waits for r.mu; a route of a second worktree
// (G) then appends to r.folders under Front.mu; the test lets r.mu go and
// S's loop reads r.folders. Nothing orders G's write before S's read: G
// is waited for by polling a file with os.Stat, which the race detector
// does not count as synchronisation. With the loop reading a clone taken
// under Front.mu (as tell does) there is no race.
func TestZZStopNowAllR2LoopReadsFoldersWithoutFrontLock(t *testing.T) {
	main := newRepo(t)
	wt := r2Worktree(t, main, "r2wt")
	fr := newHooked(t, Options{Binary: filepath.Join(realTemp(t), "no-gopls")})
	ctx := context.Background()
	f, _, err := fr.route(ctx, filepath.Join(main, "a.go"), false)
	if err != nil {
		t.Fatal(err)
	}
	h := fr.Handle(main, ModeGopls, nil)
	t.Cleanup(h.Release)
	r := f.r
	mark := filepath.Join(realTemp(t), "routed")

	r.mu.Lock()
	stopped := make(chan struct{})
	// S
	go func() {
		h.StopNow()
		close(stopped)
	}()
	// S waits on r.mu (its Front.mu lookup done); G: wt's first question routes it
	time.Sleep(300 * time.Millisecond)
	go func() {
		g, _, err := fr.route(ctx, filepath.Join(wt, "a.go"), false)
		if err == nil && g.r == r {
			_ = os.WriteFile(mark, nil, 0o644)
		}
	}()
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(mark); err == nil {
			break
		}
		if time.Now().After(end) {
			r.mu.Unlock()
			t.Fatal("premise: wt was not routed into main's repository in 15 s")
		}
	}
	r.mu.Unlock()
	select {
	case <-stopped:
	case <-time.After(15 * time.Second):
		t.Fatal("StopNow did not return")
	}
}
