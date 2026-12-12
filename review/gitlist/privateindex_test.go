package gitlist

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// fileState is one file of a .git folder as a person's git would notice
// a change to it.
type fileState struct {
	ino   uint64
	size  int64
	mtime time.Time
	sum   [32]byte
}

// gitDirSnapshot is every regular file below root (a .git folder).
func gitDirSnapshot(t *testing.T, root string) map[string]fileState {
	t.Helper()
	out := map[string]fileState{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		out[rel] = fileState{ino: fi.Sys().(*syscall.Stat_t).Ino, size: fi.Size(), mtime: fi.ModTime(), sum: sha256.Sum256(b)}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// sameGitDir fails the test for every file of root created, removed or
// changed since before. git itself bumps the mtime of a split index's
// shared part (sharedindex.*) whenever it reads the index; only that is
// allowed.
func sameGitDir(t *testing.T, root string, before map[string]fileState) {
	t.Helper()
	after := gitDirSnapshot(t, root)
	for name, a := range after {
		b, ok := before[name]
		switch {
		case !ok:
			t.Errorf("%s: created by the list", name)
		case a.ino != b.ino, a.size != b.size, a.sum != b.sum:
			t.Errorf("%s: written by the list", name)
		case !a.mtime.Equal(b.mtime) && !strings.HasPrefix(filepath.Base(name), "sharedindex."):
			t.Errorf("%s: mtime changed by the list", name)
		}
	}
	for name := range before {
		if _, ok := after[name]; !ok {
			t.Errorf("%s: removed by the list", name)
		}
	}
}

// touchAll gives every file in names a newer mtime, bytes unchanged.
func touchAll(t *testing.T, dir string, names ...string) {
	t.Helper()
	later := time.Now().Add(2 * time.Second)
	for _, n := range names {
		if err := os.Chtimes(filepath.Join(dir, n), later, later); err != nil {
			t.Fatal(err)
		}
	}
}

// ownTemp points TMPDIR at a fresh folder and returns a func that lists
// what gitlist left in it.
func ownTemp(t *testing.T) func() []string {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	return func() []string {
		ents, _ := os.ReadDir(tmp)
		var left []string
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), "kaagaz-gitlist-") {
				left = append(left, e.Name())
			}
		}
		return left
	}
}

func rowStatus(res *Result) []string {
	var out []string
	for _, r := range res.Rows {
		out = append(out, r.Status.String()+" "+r.Path)
	}
	return out
}

// A file rewritten in the very instant the index was written, with the
// same size (and the same mtime the index holds for it), is listed as
// changed: the copy keeps the real index's mtime, so git still calls the
// entry racy and reads the file's bytes. ctime is not trusted here, so
// only the racy check can find the change. A copy with a fresh mtime
// would make git trust the stale stat and hide the file.
func TestListRacySameInstantSameSize(t *testing.T) {
	dir := newRepo(t)
	git(t, dir, "config", "core.trustctime", "false")
	m0 := time.Now().Add(-10 * time.Second).Truncate(time.Second)
	a := filepath.Join(dir, "a.txt")
	write(t, dir, "a.txt", "aaaa\n")
	write(t, dir, "b.txt", "b\n")
	if err := os.Chtimes(a, m0, m0); err != nil {
		t.Fatal(err)
	}
	commitAll(t, dir) // the index holds a.txt with mtime m0, size 5
	write(t, dir, "a.txt", "zzzz\n")
	if err := os.Chtimes(a, m0, m0); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(dir, ".git", "index")
	if err := os.Chtimes(index, m0, m0); err != nil { // the index written in that instant
		t.Fatal(err)
	}
	before := gitDirSnapshot(t, filepath.Join(dir, ".git"))
	_, res := list(t, dir, Options{})
	if r := rowOf(res, "a.txt"); r == nil || r.Status != Modified || len(res.Rows) != 1 {
		t.Fatalf("a.txt was rewritten in the index's instant with the same size: rows %q", rowStatus(res))
	}
	sameGitDir(t, filepath.Join(dir, ".git"), before)
}

// A linked worktree (its .git is a file; its index is
// .git/worktrees/NAME/index): the list reads that worktree's own index,
// and nothing in the main repository's .git changes.
func TestListLinkedWorktreeLeavesGitDirAlone(t *testing.T) {
	dir := newRepo(t)
	var names []string
	for i := range 50 {
		names = append(names, fmt.Sprintf("f%02d.txt", i))
		write(t, dir, names[i], fmt.Sprintf("%d\n", i))
	}
	commitAll(t, dir)
	wt := filepath.Join(t.TempDir(), "wt")
	git(t, dir, "worktree", "add", "-q", "-b", "side", wt)
	write(t, wt, "f00.txt", "changed in the worktree\n")
	git(t, wt, "rm", "-q", "--cached", "f01.txt") // only the worktree's index knows this
	touchAll(t, wt, names[2:]...)
	before := gitDirSnapshot(t, filepath.Join(dir, ".git"))
	_, res := list(t, wt, Options{})
	got := strings.Join(rowStatus(res), ",")
	if got != "modified f00.txt,untracked f01.txt" && got != "modified f00.txt,deleted f01.txt,untracked f01.txt" {
		t.Errorf("rows %q", got)
	}
	sameGitDir(t, filepath.Join(dir, ".git"), before)
}

// A split index (core.splitIndex=true, a shared part in .git): the list
// reads it and writes no new shared part into .git.
func TestListSplitIndexLeavesGitDirAlone(t *testing.T) {
	dir := newRepo(t)
	git(t, dir, "config", "core.splitIndex", "true")
	git(t, dir, "config", "splitIndex.maxPercentChange", "0") // every write makes a new shared part
	var names []string
	for i := range 50 {
		names = append(names, fmt.Sprintf("f%02d.txt", i))
		write(t, dir, names[i], fmt.Sprintf("%d\n", i))
	}
	commitAll(t, dir)
	shared, _ := filepath.Glob(filepath.Join(dir, ".git", "sharedindex.*"))
	if len(shared) == 0 {
		t.Fatal("no split index made")
	}
	write(t, dir, "f00.txt", "changed\n")
	touchAll(t, dir, names[1:]...)
	before := gitDirSnapshot(t, filepath.Join(dir, ".git"))
	_, res := list(t, dir, Options{})
	if got := strings.Join(rowStatus(res), ","); got != "modified f00.txt" {
		t.Errorf("rows %q", got)
	}
	sameGitDir(t, filepath.Join(dir, ".git"), before)
}

// A submodule's files touched: neither the superproject's .git nor the
// submodule's is written.
func TestListSubmoduleLeavesIndexesAlone(t *testing.T) {
	dir := newRepo(t)
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, sub, "init", "-q", "-b", "main", ".")
	var names []string
	for i := range 30 {
		names = append(names, fmt.Sprintf("s%02d.txt", i))
		write(t, sub, names[i], fmt.Sprintf("%d\n", i))
	}
	commitAll(t, sub)
	c1 := strings.TrimSpace(git(t, sub, "rev-parse", "HEAD"))
	write(t, dir, "top.txt", "t\n")
	git(t, dir, "add", "top.txt")
	git(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+c1+",sub")
	git(t, dir, "commit", "-q", "-m", "with sub")
	touchAll(t, sub, names...)
	touchAll(t, dir, "top.txt")
	beforeTop := gitDirSnapshot(t, filepath.Join(dir, ".git"))
	beforeSub := gitDirSnapshot(t, filepath.Join(sub, ".git"))
	_, res := list(t, dir, Options{})
	if len(res.Rows) != 0 {
		t.Errorf("rows %q", rowStatus(res))
	}
	sameGitDir(t, filepath.Join(dir, ".git"), beforeTop)
	sameGitDir(t, filepath.Join(sub, ".git"), beforeSub)
}

// A repository with no index yet: the list works and makes none.
func TestListNoIndexYet(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "new.txt", "n\n")
	left := ownTemp(t)
	_, res := list(t, dir, Options{})
	if got := strings.Join(rowStatus(res), ","); got != "untracked new.txt" {
		t.Errorf("rows %q", got)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git", "index")); err == nil {
		t.Error("the list made .git/index")
	}
	if l := left(); len(l) != 0 {
		t.Errorf("left in TMPDIR: %q", l)
	}
}

// GIT_INDEX_FILE in our own environment is not followed (gitEnv drops
// it): the list reads the repository's index, and the named file is not
// made.
func TestListIgnoresOwnGitIndexFile(t *testing.T) {
	dir, index := touchedRepo(t, 20)
	write(t, dir, "d00/f0000.txt", "changed\n")
	stray := filepath.Join(t.TempDir(), "stray-index")
	t.Setenv("GIT_INDEX_FILE", stray)
	before := readIndexState(t, index)
	_, res := list(t, dir, Options{})
	if got := strings.Join(rowStatus(res), ","); got != "modified d00/f0000.txt" {
		t.Errorf("rows %q", got)
	}
	if _, err := os.Lstat(stray); err == nil {
		t.Error("GIT_INDEX_FILE from our environment was written")
	}
	if d := before.diff(readIndexState(t, index)); d != "" {
		t.Errorf(".git/index: %s", d)
	}
}

// Lists at once on one Lister each read their own copy: all answer
// right, the index is left alone, and no copy is left behind.
func TestListsAtOnce(t *testing.T) {
	dir, index := touchedRepo(t, 300)
	write(t, dir, "d00/f0000.txt", "changed\n")
	left := ownTemp(t)
	before := readIndexState(t, index)
	l, err := New(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		wg.Go(func() {
			res, err := l.List(context.Background(), "")
			if err == nil && strings.Join(rowStatus(res), ",") != "modified d00/f0000.txt" {
				err = fmt.Errorf("rows %q", rowStatus(res))
			}
			errs[i] = err
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("list %d: %v", i, err)
		}
	}
	if d := before.diff(readIndexState(t, index)); d != "" {
		t.Errorf(".git/index: %s", d)
	}
	if l := left(); len(l) != 0 {
		t.Errorf("left in TMPDIR: %q", l)
	}
}

// The copy is removed on every way out of List: an error, a cancel, a
// Close, a panic, and a copy that could not be made (which is an error,
// never a fall back to the person's index).
func TestListRemovesIndexCopy(t *testing.T) {
	dir, index := touchedRepo(t, 50)
	write(t, dir, "d00/f0000.txt", "changed\n")

	open := func(t *testing.T, hook func(what string)) *Lister {
		var armed atomic.Bool
		l, err := New(context.Background(), dir, Options{started: func(what string, _ int) {
			if armed.Load() {
				hook(what)
			}
		}})
		if err != nil {
			t.Fatal(err)
		}
		armed.Store(true)
		t.Cleanup(func() { l.Close() })
		return l
	}

	t.Run("bad base", func(t *testing.T) {
		left := ownTemp(t)
		l := open(t, func(string) {})
		if _, err := l.List(context.Background(), "no-such-base"); KindOf(err) != BadBase {
			t.Fatalf("err %v", err)
		}
		if l := left(); len(l) != 0 {
			t.Errorf("left: %q", l)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		left := ownTemp(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		l := open(t, func(what string) {
			if what == "git diff" {
				cancel()
			}
		})
		if _, err := l.List(ctx, ""); KindOf(err) != Timeout {
			t.Fatalf("err %v", err)
		}
		if l := left(); len(l) != 0 {
			t.Errorf("left: %q", l)
		}
	})
	t.Run("close", func(t *testing.T) {
		left := ownTemp(t)
		var l *Lister
		l = open(t, func(what string) {
			if what == "git diff" {
				go l.Close()
			}
		})
		if _, err := l.List(context.Background(), ""); KindOf(err) != Closed {
			t.Fatalf("err %v", err)
		}
		if l := left(); len(l) != 0 {
			t.Errorf("left: %q", l)
		}
	})
	t.Run("panic", func(t *testing.T) {
		left := ownTemp(t)
		l := open(t, func(what string) {
			if what == "git rev-parse" { // resolveBase, on List's own goroutine
				panic("boom")
			}
		})
		func() {
			defer func() {
				if r := recover(); r != "boom" {
					t.Fatalf("recovered %v", r)
				}
			}()
			l.List(context.Background(), "")
		}()
		if l := left(); len(l) != 0 {
			t.Errorf("left: %q", l)
		}
	})
	t.Run("unreadable index", func(t *testing.T) {
		left := ownTemp(t)
		l := open(t, func(string) {})
		before := readIndexState(t, index)
		if err := os.Chmod(index, 0); err != nil {
			t.Fatal(err)
		}
		_, err := l.List(context.Background(), "")
		os.Chmod(index, 0o644)
		if KindOf(err) != Failed || !strings.Contains(err.Error(), "copy of the index") {
			t.Fatalf("err %v", err)
		}
		if d := before.diff(readIndexState(t, index)); d != "" {
			t.Errorf(".git/index: %s", d)
		}
		if l := left(); len(l) != 0 {
			t.Errorf("left: %q", l)
		}
	})
}

// A list reads one copy of the index, taken at its start: an index
// replaced while it runs (here a `git add` right after the copy) changes
// nothing in that list's answer, and the next list sees the new index.
func TestListReadsOneIndex(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	commitAll(t, dir)
	write(t, dir, "new.txt", "n\n")
	var once sync.Once
	var addErr error
	var armed atomic.Bool
	l, err := New(context.Background(), dir, Options{started: func(what string, _ int) {
		if armed.Load() {
			once.Do(func() {
				if out, err := execGit(dir, "add", "new.txt").CombinedOutput(); err != nil {
					addErr = errors.New(string(out))
				}
			})
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	armed.Store(true)
	res, err := l.List(context.Background(), "")
	if err != nil || addErr != nil {
		t.Fatal(err, addErr)
	}
	if got := strings.Join(rowStatus(res), ","); got != "untracked new.txt" {
		t.Errorf("first list: rows %q, want the index as it was when the list began", got)
	}
	res, err = l.List(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(rowStatus(res), ","); got != "added new.txt" {
		t.Errorf("second list: rows %q", got)
	}
}

// Lists one after another over stale stats (each with a new Lister, as
// the review does) each see a change to a file and every change to the
// person's index.
func TestListsFollowIndexChanges(t *testing.T) {
	dir, index := touchedRepo(t, 300)
	write(t, dir, "d00/f0000.txt", "changed\n")
	left := ownTemp(t)
	rows := func(want string) {
		t.Helper()
		_, res := list(t, dir, Options{})
		if got := strings.Join(rowStatus(res), ","); got != want {
			t.Fatalf("rows %q, want %q", got, want)
		}
	}
	rows("modified d00/f0000.txt")
	rows("modified d00/f0000.txt")

	// A file changed.
	write(t, dir, "d01/f0001.txt", "changed too\n")
	rows("modified d00/f0000.txt,modified d01/f0001.txt")

	// The person's index changes.
	git(t, dir, "add", "d00/f0000.txt")
	rows("modified d00/f0000.txt,modified d01/f0001.txt") // staged or not, it differs from HEAD
	git(t, dir, "rm", "-q", "--cached", "d02/f0002.txt")
	rows("modified d00/f0000.txt,modified d01/f0001.txt,untracked d02/f0002.txt")

	// An index with a new mtime is left alone too.
	b, _ := os.ReadFile(index)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(index, later, later); err != nil {
		t.Fatal(err)
	}
	rows("modified d00/f0000.txt,modified d01/f0001.txt,untracked d02/f0002.txt")
	if b2, _ := os.ReadFile(index); string(b2) != string(b) {
		t.Error("the list wrote .git/index")
	}
	if l := left(); len(l) != 0 {
		t.Errorf("left in TMPDIR: %q", l)
	}
}

// gitDirNames is every entry below root (files, folders, sockets) by
// name, with its inode number.
func gitDirNames(t *testing.T, root string) map[string]uint64 {
	t.Helper()
	out := map[string]uint64{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		out[rel] = fi.Sys().(*syscall.Stat_t).Ino
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// In each kind of repository, with stale stats on every tracked file and
// one file changed, a list and Tracked leave .git holding exactly the
// same names with the same inode numbers (nothing created, removed or
// replaced), and .git/index the same file, size, mtime and bytes. The
// promise allows one thing: in a sparse-index repository git may add or
// freshen tree objects under .git/objects, as its own status does
// (objectsMay); the index files and locks are held to it there too.
func TestListGitDirNamesUnchanged(t *testing.T) {
	cases := []struct {
		name       string
		objectsMay bool                           // git may add tree objects (sparse index)
		setup      func(t *testing.T, dir string) // after the commit, before the touch
		after      func(t *testing.T, dir string) // after the touch, before the list
		check      func(t *testing.T, res *Result)
	}{
		{name: "plain"},
		{name: "filter retry",
			setup: func(t *testing.T, dir string) {
				git(t, dir, "config", "filter.fail.clean", "false")
				git(t, dir, "config", "filter.fail.required", "true")
			},
			check: func(t *testing.T, res *Result) {
				if !res.FiltersOptional {
					t.Fatalf("no filter retry: notes %q", res.Notes)
				}
			}},
		{name: "split index",
			setup: func(t *testing.T, dir string) {
				git(t, dir, "config", "core.splitIndex", "true")
				git(t, dir, "config", "splitIndex.maxPercentChange", "0")
				git(t, dir, "config", "splitIndex.sharedIndexExpire", "now")
				git(t, dir, "update-index", "--split-index")
				if m, _ := filepath.Glob(filepath.Join(dir, ".git", "sharedindex.*")); len(m) == 0 {
					t.Fatal("no split index made")
				}
			}},
		{name: "sparse index", objectsMay: true,
			setup: func(t *testing.T, dir string) {
				git(t, dir, "sparse-checkout", "init", "--cone", "--sparse-index")
				git(t, dir, "sparse-checkout", "set", "d00", "d01")
			}},
		{name: "sparse index, staged, file outside the cone", objectsMay: true,
			// git expands the index and writes its trees as objects.
			setup: func(t *testing.T, dir string) {
				git(t, dir, "sparse-checkout", "init", "--cone", "--sparse-index")
				git(t, dir, "sparse-checkout", "set", "d00", "d01")
				write(t, dir, "d01/f01.txt", "staged\n")
				git(t, dir, "add", "d01/f01.txt")
				write(t, dir, "d02/outside.txt", "outside the cone\n")
			}},
		{name: "fsmonitor on",
			after: func(t *testing.T, dir string) {
				// Set last: the test's own git would start the daemon.
				git(t, dir, "config", "core.fsmonitor", "true")
			}},
		{name: "untracked cache",
			setup: func(t *testing.T, dir string) {
				git(t, dir, "config", "core.untrackedCache", "true")
				git(t, dir, "update-index", "--untracked-cache")
				write(t, dir, "d00/new.txt", "untracked\n")
				git(t, dir, "status", "--porcelain")
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := newRepo(t)
			var names []string
			for i := range 60 {
				names = append(names, fmt.Sprintf("d%02d/f%02d.txt", i%6, i))
				write(t, dir, names[i], fmt.Sprintf("line %d\n", i))
			}
			write(t, dir, ".gitattributes", "d00/f00.txt filter=fail\n")
			commitAll(t, dir)
			if c.setup != nil {
				c.setup(t, dir)
			}
			time.Sleep(1100 * time.Millisecond) // past the index's second, and sharedIndexExpire=now
			write(t, dir, "d00/f00.txt", "changed\n")
			var there []string // a sparse checkout has only d00 and d01 on disk
			for _, n := range names[1:] {
				if _, err := os.Lstat(filepath.Join(dir, n)); err == nil {
					there = append(there, n)
				}
			}
			touchAll(t, dir, there...)
			if c.after != nil {
				c.after(t, dir)
			}
			gd := filepath.Join(dir, ".git")
			before, index := gitDirNames(t, gd), readIndexState(t, filepath.Join(gd, "index"))
			l, res := list(t, dir, Options{})
			if r := rowOf(res, "d00/f00.txt"); r == nil || r.Status != Modified {
				t.Errorf("d00/f00.txt not listed as modified: %q", rowStatus(res))
			}
			if tr, err := l.Tracked(context.Background()); err != nil || len(tr) < 10 {
				t.Errorf("Tracked: %d paths, %v", len(tr), err)
			}
			if c.check != nil {
				c.check(t, res)
			}
			after := gitDirNames(t, gd)
			allowed := func(n string) bool {
				return c.objectsMay && (n == "objects" || strings.HasPrefix(n, "objects/"))
			}
			for n, ino := range after {
				if allowed(n) {
					continue
				}
				if b, ok := before[n]; !ok {
					t.Errorf("%s: created by the list", n)
				} else if b != ino {
					t.Errorf("%s: replaced by the list (inode %d → %d)", n, b, ino)
				}
			}
			for n := range before {
				if _, ok := after[n]; !ok && !allowed(n) {
					t.Errorf("%s: removed by the list", n)
				}
			}
			if d := index.diff(readIndexState(t, filepath.Join(gd, "index"))); d != "" {
				t.Errorf(".git/index: %s", d)
			}
			// No file monitor daemon: this test's own git would start one.
			if out, err := execGit(dir, "-c", "core.fsmonitor=false", "status", "--short").CombinedOutput(); err != nil {
				t.Errorf("git status after the list: %v\n%s", err, out)
			}
		})
	}
}

// The promise in a sparse-index repository with a staged edit and a file
// outside the cone (git expands the index there, and may add or freshen
// tree objects): during a List and during a Tracked, no *.lock appears
// anywhere under .git (polled with a walk of all of .git while each
// runs), and the index is the same file, size, mtime and bytes after,
// and any sharedindex.* the same file, size and bytes (git itself bumps
// its mtime on every read of a split index). Stale stats on every tracked file in the cone
// make git want to write the index.
func TestSparseIndexNoLockNoIndexWrite(t *testing.T) {
	dir := newRepo(t)
	git(t, dir, "config", "core.splitIndex", "true")
	var names []string
	for i := range 600 {
		names = append(names, fmt.Sprintf("d%d/f%03d.txt", i%3, i))
		write(t, dir, names[i], fmt.Sprintf("line %d\n", i))
	}
	commitAll(t, dir)
	git(t, dir, "sparse-checkout", "init", "--cone", "--sparse-index")
	git(t, dir, "sparse-checkout", "set", "d0")
	write(t, dir, "d0/f000.txt", "staged\n")
	git(t, dir, "add", "d0/f000.txt")
	write(t, dir, "d1/outside.txt", "outside the cone\n")
	var cone []string
	for _, n := range names {
		if strings.HasPrefix(n, "d0/") {
			cone = append(cone, n)
		}
	}
	touchAll(t, dir, cone...)
	gd := filepath.Join(dir, ".git")
	indexFiles := func() map[string]indexState {
		out := map[string]indexState{"index": readIndexState(t, filepath.Join(gd, "index"))}
		shared, _ := filepath.Glob(filepath.Join(gd, "sharedindex.*"))
		for _, p := range shared {
			out[filepath.Base(p)] = readIndexState(t, p)
		}
		return out
	}
	before := indexFiles()
	if len(before) < 2 {
		t.Fatal("no split index made")
	}

	// watch walks .git until stop, and returns every *.lock it saw.
	watch := func(stop <-chan struct{}) <-chan []string {
		out := make(chan []string, 1)
		go func() {
			seen := map[string]bool{}
			for walks := 0; ; walks++ {
				filepath.WalkDir(gd, func(p string, d fs.DirEntry, err error) error {
					if err == nil && strings.HasSuffix(p, ".lock") {
						seen[p] = true
					}
					return nil
				})
				select {
				case <-stop:
					var l []string
					for p := range seen {
						l = append(l, p)
					}
					out <- l
					return
				default:
				}
			}
		}()
		return out
	}
	l, err := New(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for _, step := range []struct {
		name string
		run  func() error
	}{
		{"List", func() error {
			res, err := l.List(context.Background(), "")
			if err == nil && rowOf(res, "d0/f000.txt") == nil {
				err = fmt.Errorf("the staged edit is not listed: %q", rowStatus(res))
			}
			return err
		}},
		{"Tracked", func() error {
			tr, err := l.Tracked(context.Background())
			if err == nil && len(tr) != len(names) {
				err = fmt.Errorf("Tracked: %d paths, want %d", len(tr), len(names))
			}
			return err
		}},
	} {
		stop := make(chan struct{})
		locks := watch(stop)
		err := step.run()
		close(stop)
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if l := <-locks; len(l) != 0 {
			t.Errorf("%s: locks appeared under .git: %q", step.name, l)
		}
		after := indexFiles()
		for n, b := range before {
			a, ok := after[n]
			if !ok {
				t.Errorf("%s: %s removed", step.name, n)
				continue
			}
			if n != "index" {
				// git sets a shared index's mtime to now whenever it reads
				// the split index (plain `git ls-files` does too): the one
				// change allowed.
				a.mtime = b.mtime
			}
			if d := b.diff(a); d != "" {
				t.Errorf("%s: %s: %s", step.name, n, d)
			}
		}
		for n := range after {
			if _, ok := before[n]; !ok {
				t.Errorf("%s: %s created", step.name, n)
			}
		}
	}
}
