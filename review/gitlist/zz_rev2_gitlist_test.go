package gitlist

// Second review of the fix round (temporary index, NoLongerTracked routes,
// sorted-prefix cuts, Converts). Reviewer tests only.

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// rev2TmpDir points TMPDIR at a fresh folder, so a test can see what the
// package leaves there.
func rev2TmpDir(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	t.Setenv("TMPDIR", d)
	return d
}

func rev2Leftovers(t *testing.T, tmp string) []string {
	t.Helper()
	ents, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out
}

func rev2GitDirNames(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(filepath.Join(dir, ".git"), func(p string, d os.DirEntry, err error) error {
		if err == nil {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, rel)
		}
		return nil
	})
	slices.Sort(out)
	return out
}

// The temporary index must stay in our own folder. With core.splitIndex
// (a repository setting git documents for big repositories), `git
// update-index` on GIT_INDEX_FILE writes its shared index as
// .git/sharedindex.<sha>: a file inside the repository that RemoveAll of the
// temp folder never removes, one more per distinct set of files no longer
// tracked. The real index must not change either.
func TestZZRev2TempIndexStaysOutOfGit(t *testing.T) {
	for _, split := range []bool{false, true} {
		t.Run(fmt.Sprintf("splitIndex=%v", split), func(t *testing.T) {
			dir := newRepo(t)
			tmp := rev2TmpDir(t)
			if split {
				git(t, dir, "config", "core.splitIndex", "true")
			}
			write(t, dir, "a.go", "package a\n")
			write(t, dir, "b.go", "package b\n")
			write(t, dir, "c.go", "package c\n")
			commitAll(t, dir)
			git(t, dir, "rm", "-q", "--cached", "a.go", "b.go")
			write(t, dir, "a.go", "package a\n\nfunc A() {}\n")
			before := rev2GitDirNames(t, dir)
			idx := filepath.Join(dir, ".git", "index")
			ib, _ := os.ReadFile(idx)
			ist, _ := os.Stat(idx)
			// Past git's racy-timestamp window, so a rewrite would show.
			time.Sleep(1100 * time.Millisecond)

			_, res := list(t, dir, Options{})
			if r := rowOf(res, "a.go"); r == nil || !r.NoLongerTracked() || !r.Counted || r.Added != 2 {
				t.Errorf("a.go: %+v", r)
			}
			after := rev2GitDirNames(t, dir)
			var added []string
			for _, p := range after {
				if !slices.Contains(before, p) {
					added = append(added, p)
				}
			}
			if len(added) > 0 {
				t.Errorf("List wrote inside .git: %q", added)
			}
			ia, _ := os.ReadFile(idx)
			ast, _ := os.Stat(idx)
			if !bytes.Equal(ib, ia) || !ist.ModTime().Equal(ast.ModTime()) {
				t.Errorf("the real index changed (mtime %v -> %v)", ist.ModTime(), ast.ModTime())
			}
			if left := rev2Leftovers(t, tmp); len(left) > 0 {
				t.Errorf("left in TMPDIR: %q", left)
			}
		})
	}
}

// A timeout or a Close during the count leaves nothing in TMPDIR, and
// concurrent Listers do not share a temporary index.
func TestZZRev2TempIndexCleanup(t *testing.T) {
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	dir := newRepo(t)
	write(t, dir, "a.go", "a\n")
	write(t, dir, "b.go", "b\n")
	commitAll(t, dir)
	git(t, dir, "rm", "-q", "--cached", "a.go")
	write(t, dir, "a.go", "a\nmore\n")

	t.Run("timeout in update-index", func(t *testing.T) {
		limitScales(t, "git update-index", func(limit time.Duration, mark string, held func(error) bool) {
			tmp := rev2TmpDir(t)
			slow := fakeGit(t, `for a in "$@"; do [ "$a" = update-index ] && { : >"`+mark+`"; sleep 30; exit 1; }; done; exec "`+real+`" "$@"`)
			l, err := New(context.Background(), dir, Options{Git: slow, Timeout: limit})
			if !held(err) {
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			res, err := l.List(context.Background(), "")
			if !held(err) {
				return
			}
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if r := rowOf(res, "a.go"); r == nil || !r.NoLongerTracked() || r.Counted {
				t.Errorf("a.go after a cut count: %+v", r)
			}
			if left := rev2Leftovers(t, tmp); len(left) > 0 {
				t.Errorf("left in TMPDIR: %q", left)
			}
		})
	})
	t.Run("Close during update-index", func(t *testing.T) {
		tmp := rev2TmpDir(t)
		slow := fakeGit(t, `for a in "$@"; do [ "$a" = update-index ] && { sleep 30; exit 1; }; done; exec "`+real+`" "$@"`)
		l, err := New(context.Background(), dir, Options{Git: slow})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { _, err := l.List(context.Background(), ""); done <- err }()
		time.Sleep(600 * time.Millisecond)
		l.Close()
		select {
		case err := <-done:
			if KindOf(err) != Closed {
				t.Errorf("List after Close: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("List did not stop after Close")
		}
		if left := rev2Leftovers(t, tmp); len(left) > 0 {
			t.Errorf("left in TMPDIR: %q", left)
		}
	})
	t.Run("concurrent Listers", func(t *testing.T) {
		tmp := rev2TmpDir(t)
		var wg sync.WaitGroup
		errs := make(chan string, 16)
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				l, err := New(context.Background(), dir, Options{})
				if err != nil {
					errs <- err.Error()
					return
				}
				defer l.Close()
				res, err := l.List(context.Background(), "")
				if err != nil {
					errs <- err.Error()
					return
				}
				if r := rowOf(res, "a.go"); r == nil || !r.Counted || r.Added != 1 || r.Deleted != 0 {
					errs <- fmt.Sprintf("a.go %+v notes %q", r, res.Notes)
				}
			}()
		}
		wg.Wait()
		close(errs)
		for e := range errs {
			t.Error(e)
		}
		if left := rev2Leftovers(t, tmp); len(left) > 0 {
			t.Errorf("left in TMPDIR: %q", left)
		}
	})
}

// Route: the file was renamed in the index (git mv a b) and a.go was made
// again on disk. The base has a.go, the index does not, it is on disk: a
// commit deletes it from the repository (the rename's old side). It must be
// NoLongerTracked with its base id and counts, not a new untracked file.
func TestZZRev2RenameSourceBackOnDisk(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.go", "package a\n\nfunc A() {}\n")
	commitAll(t, dir)
	git(t, dir, "mv", "a.go", "b.go")
	write(t, dir, "a.go", "package a\n\nfunc A() {}\nfunc B() {}\n")
	_, res := list(t, dir, Options{})
	if r := rowOf(res, "b.go"); r == nil || r.Status != Renamed || r.OldPath != "a.go" {
		t.Errorf("b.go: %+v", r)
	}
	r := rowOf(res, "a.go")
	if r == nil || r.Status != Untracked || !r.NoLongerTracked() || r.BaseID == "" || !r.Counted || r.Added != 1 {
		t.Errorf("a.go (base file, out of the index, on disk): %+v", r)
	}
}

// Cuts: for every MaxRows the rows are the prefix of the full sorted list,
// More is exactly how many rows of the full list are missing, and a kept
// folder row says the same Files and BaseFiles as in the full list. Deleted
// rows folded into a folder row (git rm -r --cached d) are not rows of the
// full list, so they must not count in More, and a cut of the diff must not
// shrink the folder's BaseFiles.
func TestZZRev2CutOracle(t *testing.T) {
	dir := newRepo(t)
	for i := range 3 {
		write(t, dir, fmt.Sprintf("d/x%d.go", i), "x\n")
	}
	write(t, dir, "m.go", "m\n")
	write(t, dir, "n.go", "n\n")
	write(t, dir, "r1.go", "package r\n\nfunc R() { /* long enough to be a rename */ }\n")
	write(t, dir, "z.go", "z\n")
	commitAll(t, dir)
	git(t, dir, "rm", "-q", "-r", "--cached", "d")
	git(t, dir, "rm", "-q", "--cached", "n.go")
	git(t, dir, "mv", "r1.go", "r2.go")
	write(t, dir, "m.go", "m2\n")
	write(t, dir, "z.go", "z2\n")
	write(t, dir, "e/new.go", "e\n")
	write(t, dir, "a.go", "a\n")
	_, full := list(t, dir, Options{})
	fp := paths(full)
	for max := 1; max <= len(full.Rows)+1; max++ {
		_, res := list(t, dir, Options{MaxRows: max})
		want := fp[:min(max, len(fp))]
		if got := paths(res); !slices.Equal(got, want) {
			t.Errorf("max %d: rows %q, want %q", max, got, want)
		}
		if wantMore := len(fp) - min(max, len(fp)); res.More != wantMore {
			t.Errorf("max %d: More %d, want %d (claim %q)", max, res.More, wantMore, res.Claim())
		}
		for i := range res.Rows {
			r := &res.Rows[i]
			if f := rowOf(full, r.Path); f != nil && r.IsDir() && (r.Files != f.Files || r.BaseFiles != f.BaseFiles) {
				t.Errorf("max %d: %q files %d/%d basefiles %d/%d (cut/full)", max, r.Path, r.Files, f.Files, r.BaseFiles, f.BaseFiles)
			}
		}
	}
}

// Converts against git itself: a file whose bytes git changes on the way
// into the object store (hash-object --path vs --no-filters differ) must
// have Converts. Cases: core.autocrlf written with no value (git reads a
// bare boolean as true), core.autocrlf=2 (an integer: true), `text -crlf`
// (text wins; -crlf only counts when text is unspecified), and `ident`
// ($Id: ...$ collapses to $Id$).
func TestZZRev2ConvertsMatchesGit(t *testing.T) {
	type tc struct {
		name, attrs, config, file, body string
	}
	for _, c := range []tc{
		{"bare autocrlf", "", "[core]\n\tautocrlf\n", "p.go", "a\r\nb\r\n"},
		{"autocrlf=2", "", "[core]\n\tautocrlf = 2\n", "p.go", "a\r\nb\r\n"},
		{"text -crlf", "*.tc text -crlf\n", "", "x.tc", "a\r\nb\r\n"},
		{"ident", "*.c ident\n", "", "x.c", "/* $Id: 0123456789abcdef0123456789abcdef01234567 $ */\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := newRepo(t)
			if c.attrs != "" {
				write(t, dir, ".gitattributes", c.attrs)
			}
			write(t, dir, c.file, "base\n")
			commitAll(t, dir)
			if c.config != "" {
				f, err := os.OpenFile(filepath.Join(dir, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				f.WriteString(c.config)
				f.Close()
			}
			write(t, dir, c.file, c.body)
			filtered := strings.TrimSpace(git(t, dir, "hash-object", "--path="+c.file, c.file))
			raw := strings.TrimSpace(git(t, dir, "hash-object", "--no-filters", c.file))
			if filtered == raw {
				t.Fatalf("setup: git does not convert %s (%s)", c.file, raw)
			}
			_, res := list(t, dir, Options{})
			if r := rowOf(res, c.file); r == nil || !r.Converts {
				t.Errorf("%s: git converts it (hash %s on disk, %s stored) but Converts=false: %+v", c.file, raw, filtered, r)
			}
		})
	}
}

// Route: stop tracking a generated folder and ignore it (git rm -r --cached
// gen; echo gen/ >> .gitignore), the usual way to do it. Every file is on
// disk, so none may say deleted. Past maxDeletedChecked (5000) the rest stay
// Deleted today, with a note: the row's status is still false.
func TestZZRev2IgnoredFolderPastCheckCap(t *testing.T) {
	dir := newRepo(t)
	n := maxDeletedChecked + 50
	for i := range n {
		write(t, dir, fmt.Sprintf("gen/%02d/f%05d.pb.go", i%40, i), "g\n")
	}
	write(t, dir, "keep.go", "k\n")
	commitAll(t, dir)
	git(t, dir, "rm", "-q", "-r", "--cached", "gen")
	write(t, dir, ".gitignore", "gen/\n")
	_, res := list(t, dir, Options{})
	deleted := 0
	for _, r := range res.Rows {
		if r.Status == Deleted {
			deleted++
		}
	}
	if deleted > 0 {
		t.Errorf("%d of %d files on disk listed as deleted; notes %q", deleted, n, res.Notes)
	}
}

// Scale: 20k files taken out of the index one by one (each folder keeps a
// tracked file, so git lists them one by one) and 1 in 7 edited. The
// promise is about a second; the count against base runs after the diff,
// alone. Not in -short (setup writes 20k files).
func TestZZRev2ManyNoLongerTrackedTime(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("writes 20k files")
	}
	dir := newRepo(t)
	n := 20000
	var rm []string
	for i := range n {
		p := fmt.Sprintf("f%03d/x%05d.go", i%200, i)
		write(t, dir, p, strings.Repeat("line\n", 50))
		if i >= 200 {
			rm = append(rm, p)
		}
	}
	commitAll(t, dir)
	pl := filepath.Join(t.TempDir(), "pl")
	os.WriteFile(pl, []byte(strings.Join(rm, "\x00")), 0o644)
	git(t, dir, "rm", "-q", "--cached", "--pathspec-from-file="+pl, "--pathspec-file-nul")
	for i := 200; i < n; i += 7 {
		write(t, dir, fmt.Sprintf("f%03d/x%05d.go", i%200, i), "changed\n")
	}
	l, err := New(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	best := time.Hour
	var calls []CallTime
	for range 3 {
		res, err := l.List(context.Background(), "")
		if err != nil {
			t.Fatal(err)
		}
		if res.Took < best {
			best, calls = res.Took, res.Calls
		}
	}
	if best > loadbudget.Budget(1500*time.Millisecond) {
		t.Errorf("List best of 3: %v for %d files no longer tracked; calls %v", best, len(rm), calls)
	}
}
