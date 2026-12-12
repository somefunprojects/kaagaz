package gitlist

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestZZHyd4DeletedPathFIFO checks that a deleted file replaced by a FIFO
// (named pipe) on disk is not treated as NoLongerTracked and does not fail
// countAgainstBase with "unsupported file type".
func TestZZHyd4DeletedPathFIFO(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "pipe.txt", "hello\n")
	commitAll(t, dir)
	git(t, dir, "rm", "-q", "--cached", "pipe.txt")
	abs := filepath.Join(dir, "pipe.txt")
	if err := os.Remove(abs); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(abs, 0o644); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	l, err := New(context.Background(), dir, Options{Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	res, err := l.List(context.Background(), "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(res.Notes) > 0 {
		t.Fatalf("unexpected notes (count error on FIFO): %q", res.Notes)
	}
	r := rowOf(res, "pipe.txt")
	if r == nil || r.Status != Deleted || r.NoLongerTracked() {
		t.Fatalf("pipe.txt row = %+v; want Deleted (FIFO is not a trackable file)", r)
	}
}

// TestZZHyd4CaseOnlyUntrackedReplacement checks a deleted path when an
// untracked file or folder with different case exists on a case-insensitive FS.
func TestZZHyd4CaseOnlyUntrackedReplacement(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "Dir/a.txt", "base\n")
	commitAll(t, dir)
	git(t, dir, "config", "core.ignorecase", "true")
	git(t, dir, "rm", "-q", "Dir/a.txt")
	write(t, dir, "dir/a.txt", "new\n")

	if _, err := os.Lstat(filepath.Join(dir, "Dir", "a.txt")); err != nil {
		t.Skip("case-sensitive file system")
	}

	_, res := list(t, dir, Options{})
	if r := rowOf(res, "Dir/a.txt"); r == nil || r.Status != Deleted || r.NoLongerTracked() {
		t.Fatalf("Dir/a.txt = %+v (rows: %+v); should not be NoLongerTracked when dir/a.txt is the file on disk", r, res.Rows)
	}
}

// TestZZHyd4NFCNFDRename checks a rename between NFD and NFC on macOS APFS
// (normalization-insensitive filesystem): the old name should not appear as
// a phantom Untracked + NoLongerTracked row alongside the Rename.
func TestZZHyd4NFCNFDRename(t *testing.T) {
	dir := newRepo(t)
	nfd := "cafe\u0301.txt" // e + combining acute
	nfc := "caf\u00e9.txt"  // precomposed é
	git(t, dir, "config", "core.precomposeunicode", "false")
	write(t, dir, nfd, strings.Repeat("line\n", 10))
	commitAll(t, dir)

	git(t, dir, "-c", "core.precomposeunicode=false", "update-index", "--force-remove", "--", nfd)
	git(t, dir, "config", "core.precomposeunicode", "true")
	if _, err := os.Lstat(filepath.Join(dir, nfc)); err != nil {
		t.Skip("filesystem is normalization-sensitive")
	}
	git(t, dir, "add", nfc)

	_, res := list(t, dir, Options{})
	if len(res.Rows) != 1 || res.Rows[0].Status != Renamed || res.Rows[0].Path != nfc {
		t.Fatalf("rows = %+v; want single Renamed row to %q", res.Rows, nfc)
	}
}

// TestZZHyd4OnDiskCancelNoGoroutineLeak checks runtime.NumGoroutine immediately
// after onDisk returns on context cancellation.
func TestZZHyd4OnDiskCancelNoGoroutineLeak(t *testing.T) {
	l := &Lister{top: t.TempDir(), opt: Options{Timeout: time.Minute}}
	paths := make([]string, 400000)
	for i := range paths {
		paths[i] = fmt.Sprintf("nope/%07d", i)
	}
	before := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(5*time.Millisecond, cancel)
	_, err := l.onDisk(ctx, paths)
	// changed (manager 2026-12-04): under load onDisk can finish before the
	// 5 ms cancel lands (3 failed lands); a finished run is not a leak, so
	// only a returned error must be the cancel. The goroutine check stays.
	if err != nil && (KindOf(err) != Timeout || !strings.Contains(err.Error(), "cancelled")) {
		t.Fatalf("err = %v; want nil (finished first) or Timeout cancelled", err)
	}
	after := runtime.NumGoroutine()
	if after > before {
		t.Fatalf("goroutines still running immediately after onDisk returned: before=%d after=%d", before, after)
	}
}

// TestZZHyd4PartialCloneKeepsLocalCounts checks that in a partial clone when
// one modified file has its base blob locally and another modified file's base
// blob is missing, the file with the local blob still keeps its line counts.
func TestZZHyd4PartialCloneKeepsLocalCounts(t *testing.T) {
	src := newRepo(t)
	write(t, src, "local.txt", "a\nb\n")
	write(t, src, "missing.txt", "x\ny\n")
	commitAll(t, src)
	git(t, src, "tag", "base")
	git(t, src, "config", "uploadpack.allowFilter", "true")
	localBlob := strings.TrimSpace(git(t, src, "rev-parse", "base:local.txt"))

	d := filepath.Join(t.TempDir(), "c")
	git(t, src, "clone", "-q", "--filter=blob:none", "--no-checkout", "file://"+src, d)
	git(t, d, "cat-file", "-p", localBlob) // fetch only local.txt's base blob

	write(t, d, "local.txt", "a\nb\nc\n")
	write(t, d, "missing.txt", "x\ny\nz\n")
	git(t, d, "add", "local.txt", "missing.txt")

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
		t.Fatalf("List: %v", err)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("network fetch occurred")
	}
	if r := rowOf(res, "local.txt"); r == nil || !r.Counted || r.Added != 1 {
		t.Fatalf("local.txt = %+v; want Counted=true Added=1 (its base blob is local)", r)
	}
	if r := rowOf(res, "missing.txt"); r == nil || r.Counted {
		t.Fatalf("missing.txt = %+v; want Counted=false", r)
	}
}

// TestZZHyd4PartialCloneDeletedKeepsLocalCounts checks that in a partial clone
// when only a rename source's blob is missing and a deleted file's blob is
// local, the deleted file still keeps its line counts.
func TestZZHyd4PartialCloneDeletedKeepsLocalCounts(t *testing.T) {
	src := newRepo(t)
	write(t, src, "del.txt", "d1\nd2\n")
	write(t, src, "old.txt", strings.Repeat("rename me\n", 10))
	commitAll(t, src)
	git(t, src, "tag", "base")
	git(t, src, "config", "uploadpack.allowFilter", "true")
	delBlob := strings.TrimSpace(git(t, src, "rev-parse", "base:del.txt"))

	d := filepath.Join(t.TempDir(), "c")
	git(t, src, "clone", "-q", "--filter=blob:none", "--no-checkout", "file://"+src, d)
	git(t, d, "cat-file", "-p", delBlob) // del.txt local; old.txt missing

	write(t, d, "new.txt", strings.Repeat("rename me\n", 10)+"edited\n")
	git(t, d, "add", "new.txt")
	git(t, d, "update-index", "--force-remove", "--", "del.txt", "old.txt")

	l, err := New(context.Background(), d, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	res, err := l.List(context.Background(), "base")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if r := rowOf(res, "del.txt"); r == nil || !r.Counted || r.Deleted != 2 {
		t.Fatalf("del.txt = %+v; want Counted=true Deleted=2 (its base blob is local)", r)
	}
}
