package gitlist

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// gitEntry records the state of one file/dir inside .git for before/after comparison.
type gitEntry struct {
	rel     string
	isDir   bool
	size    int64
	modTime time.Time
	data    []byte
}

func walkGitDir(t *testing.T, dir string) map[string]gitEntry {
	t.Helper()
	out := map[string]gitEntry{}
	gitDir := filepath.Join(dir, ".git")
	err := filepath.WalkDir(gitDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		e := gitEntry{
			rel:     filepath.ToSlash(rel),
			isDir:   d.IsDir(),
			size:    info.Size(),
			modTime: info.ModTime(),
		}
		if !d.IsDir() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			e.data = b
		}
		out[e.rel] = e
		return nil
	})
	if err != nil {
		t.Fatalf("walkGitDir: %v", err)
	}
	return out
}

func assertGitDirUnchanged(t *testing.T, before, after map[string]gitEntry) {
	t.Helper()
	for k := range after {
		if _, ok := before[k]; !ok {
			t.Errorf("added inside .git: %s", k)
		}
	}
	for k, b := range before {
		a, ok := after[k]
		if !ok {
			t.Errorf("removed inside .git: %s", k)
			continue
		}
		if b.isDir != a.isDir || b.size != a.size || !bytes.Equal(b.data, a.data) {
			t.Errorf("modified inside .git: %s (size %d->%d)", k, b.size, a.size)
		}
		// Manager (2026-11-26): an mtime-only touch of sharedindex.* with the bytes unchanged
		// is git's own read under core.splitIndex (accepted NIT); bytes are still compared above.
		if !b.isDir && !b.modTime.Equal(a.modTime) && !strings.Contains(k, "sharedindex.") {
			t.Errorf("mtime changed inside .git: %s (%v -> %v)", k, b.modTime, a.modTime)
		}
	}
}

// Claim (1): deletions come from a separate diff call merged with the counted
// one, so each changed path appears exactly once, even if a file is edited or
// deleted between the two diff calls.
func TestZZHyd3DiffRaceBetweenCalls(t *testing.T) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("deleted_between_d_and_D", func(t *testing.T) {
		dir := newRepo(t)
		write(t, dir, "f.txt", "one\n")
		commitAll(t, dir)
		write(t, dir, "f.txt", "two\n")

		// Wait until --diff-filter=d has run, then delete f.txt before --diff-filter=D runs.
		marker := filepath.Join(t.TempDir(), "d_done")
		raceGit := fakeGit(t, `
case "$*" in
  *"--diff-filter=d "*)
    "`+realGit+`" "$@"
    rc=$?
    rm -f "`+filepath.Join(dir, "f.txt")+`"
    touch "`+marker+`"
    exit $rc
    ;;
  *"--diff-filter=D "*)
    i=0
    while [ ! -f "`+marker+`" ] && [ $i -lt 200 ]; do
      sleep 0.01
      i=$((i+1))
    done
    exec "`+realGit+`" "$@"
    ;;
esac
exec "`+realGit+`" "$@"
`)
		l, err := New(context.Background(), dir, Options{Git: raceGit})
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		res, err := l.List(context.Background(), "")
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, r := range res.Rows {
			if r.Path == "f.txt" {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("f.txt appeared %d times in rows: %+v", count, res.Rows)
		}
	})

	t.Run("recreated_between_D_and_d", func(t *testing.T) {
		dir := newRepo(t)
		write(t, dir, "f.txt", "one\n")
		commitAll(t, dir)
		if err := os.Remove(filepath.Join(dir, "f.txt")); err != nil {
			t.Fatal(err)
		}

		// Wait until --diff-filter=D has run, then recreate f.txt before --diff-filter=d runs.
		marker := filepath.Join(t.TempDir(), "D_done")
		raceGit := fakeGit(t, `
case "$*" in
  *"--diff-filter=D "*)
    "`+realGit+`" "$@"
    rc=$?
    printf "two\n" > "`+filepath.Join(dir, "f.txt")+`"
    touch "`+marker+`"
    exit $rc
    ;;
  *"--diff-filter=d "*)
    i=0
    while [ ! -f "`+marker+`" ] && [ $i -lt 200 ]; do
      sleep 0.01
      i=$((i+1))
    done
    exec "`+realGit+`" "$@"
    ;;
esac
exec "`+realGit+`" "$@"
`)
		l, err := New(context.Background(), dir, Options{Git: raceGit})
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		res, err := l.List(context.Background(), "")
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, r := range res.Rows {
			if r.Path == "f.txt" {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("f.txt appeared %d times in rows: %+v", count, res.Rows)
		}
	})
}

// Claim (2): with over 1000 files to count, rows return first with CountsPending
// and CountPending(ctx, res) returns the counts by path; CountPending after
// Close or cancel stops cleanly.
func TestZZHyd3CountPending(t *testing.T) {
	t.Run("mixed_600_gone_and_600_deleted_over_1000_total", func(t *testing.T) {
		dir := newRepo(t)
		const each = 600
		var goneNames []string
		for i := range each {
			p := fmt.Sprintf("g%02d/x%04d.go", i%20, i)
			write(t, dir, p, "a\nb\n")
			goneNames = append(goneNames, p)
		}
		for i := range 20 {
			write(t, dir, fmt.Sprintf("g%02d/keep.go", i), "k\n")
		}
		for i := range each {
			p := fmt.Sprintf("d%02d/y%04d.go", i%20, i)
			write(t, dir, p, "c\nd\n")
		}
		commitAll(t, dir)

		pl := filepath.Join(t.TempDir(), "pl")
		if err := os.WriteFile(pl, []byte(strings.Join(goneNames, "\x00")), 0o644); err != nil {
			t.Fatal(err)
		}
		git(t, dir, "rm", "-q", "--cached", "--pathspec-from-file="+pl, "--pathspec-file-nul")
		for i := range 20 {
			if err := os.RemoveAll(filepath.Join(dir, fmt.Sprintf("d%02d", i))); err != nil {
				t.Fatal(err)
			}
		}

		l, res := list(t, dir, Options{})
		_ = l
		// 1200 files to count (> 1000), but each bucket is 600 <= 1000.
		if res.CountsPending == 0 {
			t.Errorf("total files to count = %d (> 1000), got CountsPending = 0", 2*each)
		}
	})

	t.Run("after_close_and_cancel", func(t *testing.T) {
		dir := newRepo(t)
		n := maxCountedInList + 5
		for i := range n {
			write(t, dir, fmt.Sprintf("del/%02d/f%04d.txt", i%10, i), "line1\nline2\n")
		}
		write(t, dir, "keep.txt", "k\n")
		commitAll(t, dir)
		if err := os.RemoveAll(filepath.Join(dir, "del")); err != nil {
			t.Fatal(err)
		}

		l, res := list(t, dir, Options{})
		if res.CountsPending != n {
			t.Fatalf("CountsPending = %d, want %d", res.CountsPending, n)
		}

		// Cancelled context before CountPending.
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := l.CountPending(cctx, res)
		if err == nil || KindOf(err) != Timeout {
			t.Fatalf("cancelled CountPending: got %v (kind %v), want Timeout", err, KindOf(err))
		}

		// Close before CountPending.
		l.Close()
		_, err = l.CountPending(context.Background(), res)
		if err == nil || KindOf(err) != Closed {
			t.Fatalf("closed CountPending: got %v (kind %v), want Closed", err, KindOf(err))
		}
	})
}

// Claim (4): nothing run by the package writes inside .git, under any of:
// core.splitIndex, core.untrackedCache, index.sparse, index.skipHash,
// index.version=4, feature.manyFiles, sparse checkout.
func TestZZHyd3NothingWritesInGit(t *testing.T) {
	configs := []struct {
		name  string
		setup func(t *testing.T, dir string)
	}{
		{
			name: "core.splitIndex",
			setup: func(t *testing.T, dir string) {
				git(t, dir, "config", "core.splitIndex", "true")
				git(t, dir, "update-index", "--split-index")
			},
		},
		{
			name: "core.untrackedCache",
			setup: func(t *testing.T, dir string) {
				git(t, dir, "config", "core.untrackedCache", "true")
				git(t, dir, "update-index", "--untracked-cache")
			},
		},
		{
			name: "index.sparse",
			setup: func(t *testing.T, dir string) {
				git(t, dir, "config", "index.sparse", "true")
				git(t, dir, "sparse-checkout", "init", "--cone")
				git(t, dir, "sparse-checkout", "set", "in")
			},
		},
		{
			name: "index.skipHash",
			setup: func(t *testing.T, dir string) {
				git(t, dir, "config", "index.skipHash", "true")
			},
		},
		{
			name: "index.version=4",
			setup: func(t *testing.T, dir string) {
				git(t, dir, "config", "index.version", "4")
				git(t, dir, "update-index", "--index-version", "4")
			},
		},
		{
			name: "feature.manyFiles",
			setup: func(t *testing.T, dir string) {
				git(t, dir, "config", "feature.manyFiles", "true")
			},
		},
		{
			name: "sparse_checkout",
			setup: func(t *testing.T, dir string) {
				git(t, dir, "sparse-checkout", "set", "--no-cone", "/in/", "/a.txt", "/b.txt")
			},
		},
	}

	for _, tc := range configs {
		t.Run(tc.name, func(t *testing.T) {
			dir := newRepo(t)
			write(t, dir, "in/f.txt", "in\n")
			write(t, dir, "out/g.txt", "out\n")
			write(t, dir, "a.txt", "a\n")
			write(t, dir, "b.txt", "b\n")
			commitAll(t, dir)

			tc.setup(t, dir)

			git(t, dir, "rm", "-q", "--cached", "a.txt")
			write(t, dir, "a.txt", "a\nmodified\n")
			write(t, dir, "b.txt", "b\nmodified\n")

			// Sleep briefly so any write would have a distinct mtime.
			time.Sleep(25 * time.Millisecond)
			before := walkGitDir(t, dir)

			l, res := list(t, dir, Options{})
			if r := rowOf(res, "a.txt"); r == nil || !r.NoLongerTracked() || !r.Counted {
				t.Fatalf("a.txt: %+v", r)
			}
			// Also exercise Blob.
			if r := rowOf(res, "b.txt"); r != nil && r.BaseID != "" {
				if _, err := l.Blob(context.Background(), r.BaseID, 1<<20); err != nil {
					t.Fatalf("Blob: %v", err)
				}
			}

			after := walkGitDir(t, dir)
			assertGitDirUnchanged(t, before, after)
		})
	}
}

// Claim (5): no network fetch in a partial clone (GIT_NO_LAZY_FETCH=1,
// protocol.allow=never), for both List and Blob.
func TestZZHyd3PartialCloneNoFetch(t *testing.T) {
	src := newRepo(t)
	write(t, src, "f.txt", "one\n")
	commitAll(t, src)
	git(t, src, "config", "uploadpack.allowFilter", "true")

	realUP, err := exec.LookPath("git-upload-pack")
	if err != nil {
		out, _ := testgit.Command("", "--exec-path").Output()
		realUP = filepath.Join(strings.TrimSpace(string(out)), "git-upload-pack")
	}
	mark := filepath.Join(t.TempDir(), "fetched")
	up := filepath.Join(t.TempDir(), "upload-pack")
	if err := os.WriteFile(up, []byte("#!/bin/sh\necho x >> \""+mark+"\"\nexec \""+realUP+"\" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	cloneDir := filepath.Join(t.TempDir(), "clone")
	git(t, src, "clone", "-q", "--filter=blob:none", "file://"+src, cloneDir)
	git(t, cloneDir, "config", "remote.origin.uploadpack", up)

	// Add a new commit in src whose blob is NOT in cloneDir, then fetch metadata only.
	write(t, src, "f.txt", "two\n")
	commitAll(t, src)
	git(t, cloneDir, "fetch", "-q", "--filter=blob:none", "origin")
	missingID := strings.TrimSpace(git(t, src, "rev-parse", "HEAD:f.txt"))

	_ = os.Remove(mark)

	l, err := New(context.Background(), cloneDir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	_, _ = l.List(context.Background(), "origin/main")
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("List triggered a promisor fetch")
	}

	_, err = l.Blob(context.Background(), missingID, 1<<20)
	if err == nil {
		t.Fatal("Blob succeeded on missing partial-clone object")
	}
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("Blob triggered a promisor fetch")
	}
	_ = slices.Sort[[]string]
}
