package gitlist

// Third review round (rev3), on fix round 2 (b861ebb2). Failing
// tests only; no production code changed.

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// BIG. A generated folder taken out of the index and ignored (git rm -r
// --cached gen; gen/ in .gitignore) is the case the deletion split was
// made for (DECISIONS: "19,800 files out of the index but on disk"). Its
// files are not in git's untracked listing (ignored), so every one goes
// to the ignored-file check, whose pathspec matching is quadratic: with
// 20,000 files that call took 1.1 s at load 16 and 4.7-14 s at load
// 25-35 (rows 1.2 s, 5.3-15 s), against 72 ms for `git ls-files -o -i
// --exclude-standard -- gen`: every file walked is matched against every
// pathspec of its chunk (about 14,000 here). Promise: rows within about
// a second.
func TestZZRev3IgnoredFolderOutOfIndexRowsFast(t *testing.T) {
	loadbudget.Watch(t)
	dir := newRepo(t)
	const n = 20000
	// Fast setup: one blob for every file, the base commit built from an
	// index given whole, then the files written and the folder taken out
	// of the index.
	write(t, dir, "keep.go", "k\n")
	git(t, dir, "add", "keep.go")
	cmd := testgit.Command(dir, "hash-object", "-w", "--stdin")
	cmd.Stdin = strings.NewReader("a\nb\n")
	oidb, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	oid := strings.TrimSpace(string(oidb))
	var info strings.Builder
	for i := range n {
		p := fmt.Sprintf("gen/%03d/x%05d.go", i%200, i)
		fmt.Fprintf(&info, "100644 %s\t%s\x00", oid, p)
		write(t, dir, p, "a\nb\n")
	}
	cmd = testgit.Command(dir, "update-index", "-z", "--index-info")
	cmd.Stdin = strings.NewReader(info.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("update-index: %v %s", err, out)
	}
	git(t, dir, "commit", "-q", "-m", "c")
	git(t, dir, "rm", "-q", "-r", "--cached", "gen")
	write(t, dir, ".gitignore", "gen/\n")
	l, err := New(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.List(context.Background(), "") // warm
	res, err := l.List(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	ignoredOK := 0
	for _, r := range res.Rows {
		if r.Status == Untracked && r.Ignored && r.NoLongerTracked() {
			ignoredOK++
		}
	}
	var check time.Duration
	for _, c := range res.Calls {
		if c.Name == "ls-files ignored" {
			check = c.Took
		}
	}
	// The same answer from plain git, timed now (so load counts alike):
	// the ignored files under the folder, one walk.
	t0 := time.Now()
	plain := testgit.Command(dir, "--literal-pathspecs", "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--", "gen")
	if out, err := plain.Output(); err != nil || strings.Count(string(out), "\x00") != n {
		t.Fatalf("plain ls-files: %v, %d paths", err, strings.Count(string(out), "\x00"))
	}
	walk := time.Since(t0)
	t.Logf("rows %d (%d ignored, no longer tracked), List %v, ignored-file check %v, plain walk %v", len(res.Rows), ignoredOK, res.Took, check, walk)
	if ignoredOK != n {
		t.Errorf("%d rows ignored and no longer tracked, want %d", ignoredOK, n)
	}
	if check > 4*walk+loadbudget.Budget(250*time.Millisecond) {
		t.Errorf("the ignored-file check took %v for %d paths, plain git's walk of the same files %v; List %v (promise: rows within about a second)", check, n, walk, res.Took)
	}
}

// SMALL. In a blobless partial clone, a file deleted against the base
// whose base blob was never fetched (it was never checked out): the
// deletion needs no blob, the rename's blobs are local, yet List fails
// whole ("lazy fetching disabled"), because the counted call's
// --numstat still asks for the deleted file's blob though
// --diff-filter=d leaves it out. No rows at all; the promise is rows
// (counts may be missing or pending). Plain check, same clone:
// `git diff -z --raw -M --diff-filter=D base` and `--diff-filter=d`
// answer; `--raw -M --numstat --diff-filter=d base` dies "could not
// fetch 4bcfe98… from promisor remote".
func TestZZRev3PartialCloneDeletedBlobMissingStillRows(t *testing.T) {
	src := newRepo(t)
	write(t, src, "old.txt", "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n")
	write(t, src, "del.txt", "d\n")
	commitAll(t, src)
	git(t, src, "tag", "base")
	git(t, src, "config", "uploadpack.allowFilter", "true")
	git(t, src, "mv", "old.txt", "new.txt")
	git(t, src, "rm", "-q", "del.txt")
	commitAll(t, src)
	d := filepath.Join(t.TempDir(), "c")
	git(t, src, "clone", "-q", "--filter=blob:none", "file://"+src, d)
	git(t, d, "fetch", "-q", "--filter=blob:none", "origin", "tag", "base")
	if !strings.Contains(git(t, d, "rev-list", "--objects", "--missing=print", "base"), "?") {
		t.Fatal("no blob is missing; this proves nothing")
	}
	l, err := New(context.Background(), d, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	res, err := l.List(context.Background(), "base")
	if err != nil {
		t.Fatalf("List against a base whose deleted file's blob is not local: %v (no rows)", err)
	}
	if r := rowOf(res, "del.txt"); r == nil || r.Status != Deleted {
		t.Errorf("del.txt: %+v, want Deleted", r)
	}
	if r := rowOf(res, "new.txt"); r == nil || r.Status != Renamed {
		t.Errorf("new.txt: %+v, want Renamed", r)
	}
}

// Held. Repository settings that make git keep index side data, on a
// full List plus CountPending (files no longer tracked past the in-List
// limit, so the second call uses the temp index) and a Blob: nothing
// under .git changes. Two sets, because plain git 2.54 itself corrupts
// the index with core.splitIndex and index.skipHash together (git
// status then shows "RD del -> ./"); feature.manyFiles brings skipHash.
func TestZZRev3NothingWrittenInGitAllSettings(t *testing.T) {
	common := [][2]string{{"core.untrackedCache", "true"}, {"index.threads", "4"}, {"core.fsmonitor", "true"},
		{"core.preloadIndex", "true"}, {"gc.auto", "1"}, {"maintenance.auto", "true"}}
	for name, set := range map[string][][2]string{
		"manyFiles":  append([][2]string{{"feature.manyFiles", "true"}}, common...),
		"splitIndex": append([][2]string{{"core.splitIndex", "true"}, {"index.version", "4"}}, common...),
	} {
		t.Run(name, func(t *testing.T) { nothingWrittenInGit(t, set) })
	}
}

func nothingWrittenInGit(t *testing.T, settings [][2]string) {
	dir := newRepo(t)
	n := maxCountedInList + 10
	var names []string
	for i := range n {
		p := fmt.Sprintf("g%02d/x%04d.go", i%10, i)
		write(t, dir, p, "a\nb\n")
		names = append(names, p)
	}
	for i := range 10 {
		write(t, dir, fmt.Sprintf("g%02d/keep.go", i), "k\n")
	}
	write(t, dir, "del.go", "d\n")
	write(t, dir, "mv.go", strings.Repeat("line\n", 20))
	commitAll(t, dir)
	pl := filepath.Join(t.TempDir(), "pl")
	os.WriteFile(pl, []byte(strings.Join(names, "\x00")), 0o644)
	git(t, dir, "rm", "-q", "--cached", "--pathspec-from-file="+pl, "--pathspec-file-nul")
	os.Remove(filepath.Join(dir, "del.go"))
	git(t, dir, "mv", "mv.go", "moved.go")
	write(t, dir, "new.go", "n\n")
	for _, kv := range settings {
		git(t, dir, "config", kv[0], kv[1])
	}
	testgit.Command(dir, "-c", "core.fsmonitor=false", "status").Run() // let git write its caches now
	before := snapGit(t, dir)
	l, res := list(t, dir, Options{})
	if res.CountsPending < n {
		t.Fatalf("pending %d, want ≥ %d; rows %d notes %q", res.CountsPending, n, len(res.Rows), res.Notes)
	}
	if _, err := l.CountPending(context.Background(), res); err != nil {
		t.Fatalf("CountPending: %v", err)
	}
	r := rowOf(res, "moved.go")
	if r == nil || r.BaseID == "" {
		t.Fatalf("moved.go: %+v", r)
	}
	if _, err := l.Blob(context.Background(), r.BaseID, 1<<20); err != nil {
		t.Fatalf("Blob: %v", err)
	}
	l.Close()
	after := snapGit(t, dir)
	for p, v := range after {
		if before[p] == v {
			continue
		}
		b, _, _ := strings.Cut(before[p], "@")
		a, _, _ := strings.Cut(v, "@")
		if a == b && strings.HasPrefix(p, "sharedindex.") {
			// NIT: git freshens the shared index's mtime whenever it reads
			// a split index (read-cache.c); same bytes. DECISIONS' "nothing
			// lands in .git" holds for bytes, not for this mtime.
			t.Logf("NIT: mtime only, same bytes: %s", p)
			continue
		}
		t.Errorf("written in .git: %s (%s -> %s)", p, before[p], v)
	}
	for p := range before {
		if _, ok := after[p]; !ok {
			t.Errorf("removed from .git: %s", p)
		}
	}
}

func snapGit(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	root := filepath.Join(dir, ".git")
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			out[rel] = "dir"
		} else {
			b, _ := os.ReadFile(p)
			out[rel] = fmt.Sprintf("%x@%d", sha256.Sum256(b), info.ModTime().UnixNano())
		}
		return nil
	})
	return out
}

// SMALL (the cancelled sentence); the rest held. CountPending: twice
// gives the same answer; a cancelled context says cancelled (Kind
// Timeout) and leaves no temp folder; after Close it says Closed and
// starts no git.
func TestZZRev3CountPendingLifecycle(t *testing.T) {
	dir := newRepo(t)
	n := maxCountedInList + 5
	var names []string
	for i := range n {
		p := fmt.Sprintf("h%02d/x%04d.go", i%5, i)
		write(t, dir, p, "a\nb\n")
		names = append(names, p)
	}
	for i := range 5 {
		write(t, dir, fmt.Sprintf("h%02d/keep.go", i), "k\n")
	}
	commitAll(t, dir)
	pl := filepath.Join(t.TempDir(), "pl")
	os.WriteFile(pl, []byte(strings.Join(names, "\x00")), 0o644)
	git(t, dir, "rm", "-q", "--cached", "--pathspec-from-file="+pl, "--pathspec-file-nul")
	write(t, dir, names[0], "a\nb\nc\n")
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	p := newPids()
	l, err := New(context.Background(), dir, Options{started: p.hook()})
	if err != nil {
		t.Fatal(err)
	}
	res, err := l.List(context.Background(), "")
	if err != nil || res.CountsPending != n {
		t.Fatalf("List: %v pending %d", err, res.CountsPending)
	}
	a, err1 := l.CountPending(context.Background(), res)
	b, err2 := l.CountPending(context.Background(), res)
	if err1 != nil || err2 != nil || len(a) != n || len(b) != n || a[names[0]] != b[names[0]] || a[names[0]].Added != 1 {
		t.Fatalf("twice: %v %v, %d %d, %+v %+v", err1, err2, len(a), len(b), a[names[0]], b[names[0]])
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// DECISIONS: "A cancelled context says '… was stopped: its caller
	// cancelled it.' (Kind Timeout)". Found: "git was not found (context
	// canceled); the review needs git 2.36 or later." (cmd.Start fails on
	// a done context and run calls that NoGit). The same for List.
	if _, err := l.CountPending(ctx, res); KindOf(err) != Timeout || !strings.Contains(err.Error(), "cancelled") {
		t.Errorf("CountPending, context cancelled: kind %v, %q", KindOf(err), err)
	}
	if _, err := l.List(ctx, ""); KindOf(err) != Timeout || !strings.Contains(err.Error(), "cancelled") {
		t.Errorf("List, context cancelled: kind %v, %q", KindOf(err), err)
	}
	for _, pid := range p.all() {
		if !gone(t, pid, 3*time.Second) {
			t.Errorf("git pid %d still there", pid)
		}
	}
	l.Close()
	if _, err := l.CountPending(context.Background(), res); KindOf(err) != Closed {
		t.Errorf("after Close: %v", err)
	}
	if got := p.all(); len(got) > 0 {
		t.Errorf("CountPending after Close started git: %v", got)
	}
	if ents, _ := os.ReadDir(tmp); len(ents) > 0 {
		t.Errorf("left in TMPDIR: %v", ents)
	}
}

// Held? Many chunks of the ignored-file check, four at a time, each
// hanging: every call times out, List says Timeout, and every process
// group we started is gone (git and its child), killed by its own pid.
func TestZZRev3ChunkedIgnoredChecksAllKilled(t *testing.T) {
	loadbudget.Watch(t)
	t.Skip("superseded (manager, 2026-11-26): ruling S: the chunked ignored-file check it attacks was deleted")
	dir := newRepo(t)
	long := strings.Repeat("d", 200)
	const n = 7000 // about 1.4 MB of paths: six chunks
	for i := range n {
		write(t, dir, fmt.Sprintf("%s/%s%05d", long, long[:40], i), "x\n")
	}
	write(t, dir, "keep", "k\n")
	commitAll(t, dir)
	if err := os.RemoveAll(filepath.Join(dir, long)); err != nil {
		t.Fatal(err)
	}
	real, _ := exec.LookPath("git")
	fake := fakeGit(t, `for a in "$@"; do [ "$a" = --ignored ] && { sleep 30; exit 0; }; done; exec "`+real+`" "$@"`)
	p := newPids()
	var checks atomic.Int32
	opt := Options{Git: fake, Timeout: 700 * time.Millisecond, started: func(what string, pid int) {
		p.ch <- pid
		if what == "git ls-files" {
			checks.Add(1)
		}
	}}
	l, err := New(context.Background(), dir, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t0 := time.Now()
	_, err = l.List(context.Background(), "")
	took := time.Since(t0)
	t.Logf("List: %v after %v; ls-files calls %d", err, took, checks.Load())
	if KindOf(err) != Timeout {
		t.Errorf("List: %v, want Timeout", err)
	}
	if checks.Load() < 3+5 {
		t.Errorf("only %d ls-files calls: fewer chunks than expected; this proves less", checks.Load())
	}
	if took > loadbudget.Budget(10*time.Second) {
		t.Errorf("List took %v", took)
	}
	for _, pid := range p.all() {
		if !gone(t, pid, 5*time.Second) {
			t.Errorf("pid %d still there", pid)
		}
		if err := syscall.Kill(-pid, 0); err != syscall.ESRCH {
			t.Errorf("process group %d still has a member (%v)", pid, err)
		}
	}
}
