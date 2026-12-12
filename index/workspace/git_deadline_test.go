package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeGitRepo is TestZZHyd2GitTimeoutBackoff's setup: a repo with a
// folder over CollapseOver and a git on PATH whose ls-files appends a
// line to the returned file, then runs lsFiles (shell) in place of git.
func fakeGitRepo(t *testing.T, lsFiles string) (*Workspace, string) {
	t.Helper()
	dir := gitRepo(t)
	put(t, filepath.Join(dir, "tracked.txt"), "ok\n")
	git(t, dir, "add", "tracked.txt")
	git(t, dir, "commit", "-q", "-m", "init")
	many(t, filepath.Join(dir, "gen"), CollapseOver+5)
	oldIndex(t, dir)

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	fakeDir := t.TempDir()
	countFile := filepath.Join(fakeDir, "calls")
	script := fmt.Sprintf(`#!/bin/sh
for a in "$@"; do
  if [ "$a" = "ls-files" ]; then
    echo x >> %q
    %s
  fi
done
exec %q "$@"
`, countFile, lsFiles, realGit)
	if err := os.WriteFile(filepath.Join(fakeDir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return openWS(t, dir), countFile
}

// blamesGit: the note says git failed.
func blamesGit(note string) bool {
	return strings.Contains(note, "which files git tracks is not known") || strings.Contains(note, "did not finish")
}

// A walk that eats the caller's deadline leaves git less than gitFloor:
// git was starved, not slow. No backoff is kept, the note does not blame
// git, and the next refresh asks git.
func TestGitStarvedNoBackoff(t *testing.T) {
	w, calls := fakeGitRepo(t, "sleep 5; exit 0")
	var once sync.Once
	testHold = func(op, rel string) {
		if op == "stat" {
			once.Do(func() { time.Sleep(1250 * time.Millisecond) })
		}
	}
	t.Cleanup(func() { testHold = nil })

	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	s1, err := w.Refresh(ctx)
	testHold = nil
	if err != nil {
		t.Fatalf("starved refresh: %v; want a snapshot", err)
	}
	if blamesGit(s1.Skipped.CollapseNote) {
		t.Errorf("starved refresh's note blames git: %q", s1.Skipped.CollapseNote)
	}
	if w.col.gitErr != nil {
		t.Errorf("starved git kept a backoff: %v", w.col.gitErr)
	}
	before := countLines(t, calls)

	// The next refresh asks git; it gets a fair share (3 s) of a git that
	// sleeps 5 s: slow, so this one backs off.
	ctx2, cancel2 := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel2()
	w.Refresh(ctx2) // the walk after git may find the deadline gone: only git's record matters
	if got := countLines(t, calls); got != before+1 {
		t.Fatalf("ls-files called %d times after the starved refresh; want 1 (git asked again)", got-before)
	}
	if w.col.gitErr == nil {
		t.Fatal("git that had 3 s and did not finish kept no backoff")
	}
	start := time.Now()
	s3 := refreshed(t, w)
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("refresh during backoff took %v; blocked on git", d)
	}
	if got := countLines(t, calls); got != before+1 {
		t.Fatalf("ls-files called during backoff (%d calls)", got-before)
	}
	if !blamesGit(s3.Skipped.CollapseNote) || len(s3.Skipped.Collapsed) != 0 {
		t.Fatalf("during backoff: note %q collapsed %v; want git blamed, nothing collapsed", s3.Skipped.CollapseNote, s3.Skipped.Collapsed)
	}
}

// git failing on its own (exit non-zero, our deadline far off) backs off.
func TestGitFailureBacksOff(t *testing.T) {
	w, calls := fakeGitRepo(t, "echo broken >&2; exit 1")
	s1 := refreshed(t, w)
	if !blamesGit(s1.Skipped.CollapseNote) || w.col.gitErr == nil {
		t.Fatalf("failed git: note %q, gitErr %v; want git blamed and a backoff", s1.Skipped.CollapseNote, w.col.gitErr)
	}
	refreshed(t, w)
	if got := countLines(t, calls); got != 1 {
		t.Fatalf("ls-files called %d times; want 1 (backoff)", got)
	}
}

// git's own gitTimeout firing with time left on the caller's deadline
// backs off: a context whose deadline is later than git's own.
func TestGitOwnTimeoutBacksOff(t *testing.T) {
	old := gitTimeout
	gitTimeout = 1500 * time.Millisecond
	t.Cleanup(func() { gitTimeout = old })
	w, calls := fakeGitRepo(t, "sleep 5; exit 0")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := w.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != nil || w.col.gitErr == nil {
		t.Fatalf("git's own timeout: ctx %v, gitErr %v; want time left and a backoff", ctx.Err(), w.col.gitErr)
	}
	refreshed(t, w)
	if got := countLines(t, calls); got != 1 {
		t.Fatalf("ls-files called %d times; want 1 (backoff)", got)
	}
}

// A caller cancelling mid-git (Close, a newer click), even after git ran
// past gitFloor, keeps no backoff, and the lock is free afterwards.
func TestGitCancelledNoBackoff(t *testing.T) {
	w, calls := fakeGitRepo(t, "sleep 5; exit 0")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for countLines(t, calls) == 0 {
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(gitFloor + 200*time.Millisecond)
		cancel()
	}()
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Refresh(ctx)
	}()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("Refresh did not return after its context was cancelled")
	}
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("ctx %v; want cancelled", ctx.Err())
	}
	if !w.mu.TryLock() {
		t.Fatal("lock held after a cancelled refresh")
	}
	w.mu.Unlock()
	if w.col.gitErr != nil {
		t.Fatalf("cancelled git kept a backoff: %v", w.col.gitErr)
	}
}

// Two refreshes racing over git's record, one cancelled mid-git and one
// whose git succeeds: Refresh serialises them on w.mu, and an expired
// backoff from before does not survive the success.
func TestGitRecordRacingRefreshes(t *testing.T) {
	w, _ := fakeGitRepo(t, "sleep 0.3")
	w.col.big = true // ask git before the walk, as after any refresh that found a big folder
	w.col.gitErr, w.col.gitAt = errors.New("stale"), time.Now().Add(-2*gitRetry)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	var wg sync.WaitGroup
	var good *Snapshot
	var goodErr error
	wg.Add(2)
	go func() { defer wg.Done(); w.Refresh(ctx) }()
	go func() { defer wg.Done(); good, goodErr = w.Refresh(context.Background()) }()
	wg.Wait()
	if goodErr != nil {
		t.Fatal(goodErr)
	}
	if w.col.gitErr != nil {
		t.Fatalf("gitErr %v survived a refresh whose git succeeded", w.col.gitErr)
	}
	if len(good.Skipped.Collapsed) != 1 || good.Skipped.CollapseNote != "" {
		t.Fatalf("good refresh: collapsed %v note %q; want gen/ collapsed", good.Skipped.Collapsed, good.Skipped.CollapseNote)
	}
}
