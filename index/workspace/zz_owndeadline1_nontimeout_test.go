package workspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/gitlist"
)

// A real non-timeout git failure (NoGit, OldGit) is not starvation:
// trackedPaths must record gitErr for backoff even when ctx expired or
// was cancelled before trackedPaths inspected ctx.Err().
func TestZZOwnDeadline1NonTimeoutFailureNotStarved(t *testing.T) {
	t.Run("NoGit_expired_ctx", func(t *testing.T) {
		dir := gitRepo(t)
		put(t, filepath.Join(dir, "tracked.txt"), "ok\n")
		git(t, dir, "add", "tracked.txt")
		git(t, dir, "commit", "-q", "-m", "init")
		oldIndex(t, dir)

		t.Setenv("PATH", t.TempDir())
		w := openWS(t, dir)

		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()

		w.mu.Lock()
		_, err := w.trackedPaths(ctx)
		gitErr := w.col.gitErr
		w.mu.Unlock()

		if gitlist.KindOf(err) != gitlist.NoGit {
			t.Fatalf("err = %v (kind %v); want NoGit", err, gitlist.KindOf(err))
		}
		if gitErr == nil {
			t.Fatalf("real NoGit failure was swallowed as starved (gitErr == nil, no backoff)")
		}
	})

	t.Run("OldGit_cached_expired_ctx", func(t *testing.T) {
		dir := gitRepo(t)
		put(t, filepath.Join(dir, "tracked.txt"), "ok\n")
		git(t, dir, "add", "tracked.txt")
		git(t, dir, "commit", "-q", "-m", "init")
		oldIndex(t, dir)

		fakeDir := t.TempDir()
		script := "#!/bin/sh\necho 'git version 2.30.0'\n"
		if err := os.WriteFile(filepath.Join(fakeDir, "git"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", fakeDir)

		// First call caches OldGit in gitlist's process-wide version cache.
		w0 := openWS(t, dir)
		w0.mu.Lock()
		_, err0 := w0.trackedPaths(context.Background())
		w0.mu.Unlock()
		if gitlist.KindOf(err0) != gitlist.OldGit {
			t.Fatalf("warm err = %v (kind %v); want OldGit", err0, gitlist.KindOf(err0))
		}

		// A fresh workspace hits cached OldGit even on an expired ctx:
		// OldGit is a real git failure, not starvation.
		w := openWS(t, dir)
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()

		w.mu.Lock()
		_, err := w.trackedPaths(ctx)
		gitErr := w.col.gitErr
		w.mu.Unlock()

		if gitlist.KindOf(err) != gitlist.OldGit {
			t.Fatalf("err = %v (kind %v); want OldGit", err, gitlist.KindOf(err))
		}
		if gitErr == nil {
			t.Fatalf("real OldGit failure was swallowed as starved (gitErr == nil, no backoff)")
		}
	})
}
