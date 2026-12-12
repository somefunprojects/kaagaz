package gitlist

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// S: the stat check, doubling 5k → 10k → 20k paths (a quarter on disk):
// answers right, allocations per path flat, time roughly linear.
func TestOnDiskDoubling(t *testing.T) {
	dir := t.TempDir()
	l := &Lister{top: dir, opt: Options{Timeout: time.Minute}}
	var prev float64
	for _, n := range []int{5000, 10000, 20000} {
		paths := make([]string, n)
		for i := range n {
			paths[i] = fmt.Sprintf("d%02d/é%06d", i%50, i)
			if i%4 == 0 {
				p := filepath.Join(dir, filepath.FromSlash(paths[i]))
				os.MkdirAll(filepath.Dir(p), 0o755)
				if _, err := os.Stat(p); err != nil {
					os.WriteFile(p, nil, 0o644)
				}
			}
		}
		var a, b runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&a)
		t0 := time.Now()
		got, err := l.onDisk(context.Background(), paths)
		took := time.Since(t0)
		runtime.ReadMemStats(&b)
		if err != nil || len(got) != (n+3)/4 {
			t.Fatalf("n=%d: %d on disk, %v", n, len(got), err)
		}
		per := float64(b.Mallocs-a.Mallocs) / float64(n)
		t.Logf("n=%5d  %v  %.1f allocs/path", n, took.Round(time.Millisecond), per)
		if prev > 0 && per > 1.5*prev {
			t.Errorf("allocs per path grew %.1f -> %.1f", prev, per)
		}
		prev = per
	}
}

// S: a cancel part way through stops the pool at once, says cancelled,
// and leaves no goroutine of it.
func TestOnDiskCancelMidway(t *testing.T) {
	loadbudget.Watch(t)
	l := &Lister{top: t.TempDir(), opt: Options{Timeout: time.Minute}}
	paths := make([]string, 400000)
	for i := range paths {
		paths[i] = fmt.Sprintf("nope/%07d", i)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(5*time.Millisecond, cancel)
	t0 := time.Now()
	_, err := l.onDisk(ctx, paths)
	if KindOf(err) != Timeout || !strings.Contains(err.Error(), "cancelled") || time.Since(t0) > loadbudget.Budget(time.Second) {
		t.Fatalf("%v after %v", err, time.Since(t0))
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		buf := make([]byte, 1<<20)
		s := string(buf[:runtime.Stack(buf, true)])
		if !strings.Contains(s, "gitlist.(*Lister).onDisk") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("a goroutine of the stat pool is left:\n%s", s)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// S: what is at a deleted path decides: a symlink is the file on disk (no
// longer tracked), a folder is not (the file is gone; a folder of
// untracked files is the hidden-folder row), nothing is a deletion; below
// a root, with non-ASCII names, ignored or not.
func TestDeletedPathShapes(t *testing.T) {
	dir := newRepo(t)
	for _, n := range []string{"r/ü-link", "r/ü-dir", "r/ü-empty", "r/ü-gone", "r/ü-ign.env", "r/keep", "r/sub/f.txt"} {
		write(t, dir, n, "x\n")
	}
	commitAll(t, dir)
	git(t, dir, "rm", "-q", "--cached", "r/ü-link", "r/ü-dir", "r/ü-empty", "r/ü-gone", "r/ü-ign.env")
	abs := func(n string) string { return filepath.Join(dir, filepath.FromSlash(n)) }
	os.Remove(abs("r/ü-link"))
	os.Symlink("keep", abs("r/ü-link"))
	os.Remove(abs("r/ü-dir"))
	write(t, dir, "r/ü-dir/in.txt", "i\n")
	os.Remove(abs("r/ü-empty"))
	os.Mkdir(abs("r/ü-empty"), 0o755)
	os.Remove(abs("r/ü-gone"))
	// A folder of the base replaced by a link to a folder holding a file
	// of that name: git does not follow the link, so the file is gone.
	write(t, dir, "elsewhere/f.txt", "f\n")
	os.RemoveAll(abs("r/sub"))
	os.Symlink("../elsewhere", abs("r/sub"))
	write(t, dir, ".gitignore", "*.env\n")
	_, res := list(t, filepath.Join(dir, "r"), Options{})
	want := map[string]string{
		"r/ü-link":    "untracked nlt=true ign=false",
		"r/ü-dir":     "deleted nlt=false ign=false", // the file is gone: a folder stands there
		"r/ü-dir/":    "untracked nlt=false ign=false",
		"r/ü-empty":   "deleted nlt=false ign=false",
		"r/ü-gone":    "deleted nlt=false ign=false",
		"r/ü-ign.env": "untracked nlt=true ign=true",
		"r/sub/f.txt": "deleted nlt=false ign=false",
		"r/sub":       "untracked nlt=false ign=false",
	}
	got := map[string]string{}
	for _, r := range res.Rows {
		got[r.Path] = fmt.Sprintf("%v nlt=%v ign=%v", r.Status, r.NoLongerTracked(), r.Ignored)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("\n got %v\nwant %v", got, want)
	}
}

// 1: a blobless clone with base blobs missing in every combination
// (deleted file, modified file, rename source): rows always, counts where
// git has the blobs, the sentence, never a fetch.
func TestPartialCloneMissingBlobs(t *testing.T) {
	src := newRepo(t)
	write(t, src, "del.txt", "d\n")
	write(t, src, "mod.txt", "m\n")
	write(t, src, "old.txt", strings.Repeat("rename me\n", 10))
	write(t, src, "same.txt", "s\n")
	commitAll(t, src)
	git(t, src, "tag", "base")
	git(t, src, "config", "uploadpack.allowFilter", "true")
	blob := func(p string) string { return strings.TrimSpace(git(t, src, "rev-parse", "base:"+p)) }
	for mask := range 8 { // bit 0: del.txt's blob local, 1: mod.txt's, 2: old.txt's
		t.Run(fmt.Sprintf("local=%03b", mask), func(t *testing.T) {
			d := filepath.Join(t.TempDir(), "c")
			git(t, src, "clone", "-q", "--filter=blob:none", "--no-checkout", "file://"+src, d)
			for bit, p := range []string{"del.txt", "mod.txt", "old.txt"} {
				if mask&(1<<bit) != 0 {
					git(t, d, "cat-file", "-p", blob(p)) // fetches that one blob now
				}
			}
			// Working tree: same.txt as base (its blob fetched by the
			// checkout of that one path), mod.txt changed, old.txt moved.
			git(t, d, "checkout", "-q", "base", "--", "same.txt")
			write(t, d, "mod.txt", "m2\n")
			git(t, d, "add", "mod.txt")
			write(t, d, "new.txt", strings.Repeat("rename me\n", 10)+"edited\n") // its own blob: old.txt's stays missing
			git(t, d, "add", "new.txt")
			git(t, d, "update-index", "--force-remove", "--", "del.txt", "old.txt")
			missing := git(t, d, "rev-list", "--objects", "--missing=print", "base")
			mark := filepath.Join(t.TempDir(), "fetched")
			up := filepath.Join(t.TempDir(), "up")
			real, _ := exec.LookPath("git-upload-pack")
			os.WriteFile(up, []byte("#!/bin/sh\necho x >> "+mark+"\nexec \""+real+"\" \"$@\"\n"), 0o755)
			git(t, d, "config", "remote.origin.uploadpack", up)
			l, err := New(context.Background(), d, Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			res, err := l.List(context.Background(), "base")
			if err != nil {
				t.Fatalf("List: %v (missing %q)", err, missing)
			}
			if _, err := os.Stat(mark); err == nil {
				t.Fatal("a fetch from the promisor remote")
			}
			if r := rowOf(res, "del.txt"); r == nil || r.Status != Deleted {
				t.Errorf("del.txt: %+v", r)
			}
			if r := rowOf(res, "mod.txt"); r == nil || r.Status != Modified || (mask&2 != 0) != r.Counted {
				t.Errorf("mod.txt (base blob local %v): %+v", mask&2 != 0, r)
			}
			if r := rowOf(res, "new.txt"); r == nil {
				t.Errorf("new.txt: no row: %q", paths(res))
			}
			if mask != 7 && !res.BlobsMissing {
				t.Errorf("blobs missing, no sentence: %q", res.Claim())
			}
			t.Logf("%q", res.Claim())
		})
	}
}

// A case-only rename (git mv Ast.zig ast.zig) on a case-insensitive disk:
// the old name finds the new file, which is not the base's file left on
// disk. With core.ignorecase it is one row, the rename, as git says.
func TestCaseOnlyRename(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "src/Ast.zig", strings.Repeat("const a = 1;\n", 10))
	commitAll(t, dir)
	git(t, dir, "config", "core.ignorecase", "true")
	git(t, dir, "mv", "src/Ast.zig", "src/ast.tmp")
	git(t, dir, "mv", "src/ast.tmp", "src/ast.zig")
	if _, err := os.Lstat(filepath.Join(dir, "src", "Ast.zig")); err != nil {
		t.Skip("case-sensitive file system: nothing to test")
	}
	_, res := list(t, dir, Options{})
	if len(res.Rows) != 1 || res.Rows[0].Path != "src/ast.zig" || res.Rows[0].Status != Renamed {
		t.Fatalf("rows %+v", res.Rows)
	}
}
