package front

// Reviewer test (Neon, t3/open-two-editors 73848ce55): failing test only.
// Exposes the unsynchronized read of r.folders in Front.stopRepo (front.go:686,
// holding only r.mu) racing Front.route (front.go:429, appending to r.folders
// holding only fr.mu), while also exercising Handle.Holds() concurrently with
// StopNow/tell/setStatus under -race.

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// linkedWorktreeNamed adds a named linked worktree of main.
func linkedWorktreeNamed(t *testing.T, main, name string) string {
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

// BIG (fails under -race on both 73848ce55 and 65e3500a0): Front.stopRepo
// iterates r.folders holding only r.mu (without fr.mu), while Front.route
// appends to r.folders holding only fr.mu (without r.mu).
func TestZZTwoEditorsNeonStopNowRacesRouteOnRepoFolders(t *testing.T) {
	fk := newFake(t)
	fr := New(fk.options())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})

	main := newRepo(t)
	const nWT = 16
	wts := make([]string, nWT)
	for i := range nWT {
		wts[i] = linkedWorktreeNamed(t, main, fmt.Sprintf("wt-%d", i))
	}

	hMain := fr.Handle(main, ModeGopls, nil)
	t.Cleanup(hMain.Release)
	// Route main so fr.folders[main] exists and hMain.StopNow() enters stopRepo.
	if err := hMain.Open(filepath.Join(main, "a.go"), 1, srcA); err != nil {
		t.Fatal(err)
	}

	hs := make([]*Handle, nWT)
	for i, wt := range wts {
		hs[i] = fr.Handle(wt, ModeGopls, nil)
		t.Cleanup(hs[i].Release)
	}

	start := make(chan struct{})
	done := make(chan struct{})
	var wg sync.WaitGroup

	// StopNow goroutine: iterates r.folders under r.mu without fr.mu
	// continuously while linked worktrees are routed and appended to r.folders.
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for {
			select {
			case <-done:
				return
			default:
				hMain.StopNow()
			}
		}
	}()

	// Holds goroutine: stresses Holds() locking against StopNow / setStatus.
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for {
			select {
			case <-done:
				return
			default:
				_ = hMain.Holds()
			}
		}
	}()

	// Route goroutine: appends each linked worktree to r.folders under fr.mu without r.mu.
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(done)
		<-start
		for i, wt := range wts {
			_ = hs[i].Open(filepath.Join(wt, "a.go"), 1, srcA)
			_ = hs[i].Holds()
		}
	}()

	close(start)
	wg.Wait()
}
