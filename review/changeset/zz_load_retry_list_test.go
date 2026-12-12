package changeset

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A tracked file that vanishes during a review load (an agent's git mv,
// rm or checkout) makes git's list fail; the load lists again within the
// read passes' bound and ends loaded or torn, never with that error.

// failingList is git's list failing on its first calls with fail(n), then
// git's own answer. n counts the calls, from 1.
type failingList struct {
	GitList
	n    atomic.Int32
	fail func(n int) error
}

func (f *failingList) List(ctx context.Context, dir, base string, ignored bool) (*WorkList, error) {
	n := int(f.n.Add(1))
	if err := f.fail(n); err != nil {
		return nil, err
	}
	return f.GitList.List(ctx, dir, base, ignored)
}

// goneErr is the error git's list gives for a tracked file gone at its
// stat, as review/gitsource marks it (ErrTreeChanged).
func goneErr(p string) error {
	return treeErr{fmt.Errorf("git diff failed (exit 128): fatal: stat '%s': No such file or directory.", p)}
}

type treeErr struct{ error }

func (treeErr) Is(target error) bool { return target == ErrTreeChanged }

// countWaits replaces scanWait with one that counts the pauses and does
// not wait, running also (when set) in each.
func countWaits(t *testing.T, also func()) *atomic.Int32 {
	var n atomic.Int32
	old := scanWait
	scanWait = func(ctx context.Context, d time.Duration) {
		n.Add(1)
		if also != nil {
			also()
		}
	}
	t.Cleanup(func() { scanWait = old })
	return &n
}

func retryTree(t *testing.T) string {
	r := newRepoT(t)
	r.write("a.txt", "a\n")
	r.write("b.txt", "b\n")
	r.commit()
	r.write("a.txt", "a changed\n")
	return r.dir
}

func TestZZLoadRetryListReappears(t *testing.T) {
	dir := retryTree(t)
	waits := countWaits(t, nil)
	g := &failingList{GitList: testGit, fail: func(n int) error {
		if n == 1 {
			return goneErr("b.txt")
		}
		return nil
	}}
	cs, err := Load(context.Background(), dir, "HEAD", "", Options{Git: g})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cs.Torn {
		t.Errorf("torn, though git's second list answered")
	}
	if f := file(cs, "a.txt"); f == nil || string(f.New.Data) != "a changed\n" {
		t.Errorf("a.txt's change not loaded: %+v", f)
	}
	if g.n.Load() < 2 || waits.Load() < 1 {
		t.Errorf("lists %d, pauses %d: want a pause and a second list", g.n.Load(), waits.Load())
	}
}

func TestZZLoadRetryListVanishesEveryTry(t *testing.T) {
	dir := retryTree(t)
	waits := countWaits(t, nil)
	g := &failingList{GitList: testGit, fail: func(n int) error { return goneErr(fmt.Sprintf("f%d.txt", n)) }}
	done := make(chan struct{})
	var cs *ChangeSet
	var err error
	go func() {
		defer close(done)
		cs, err = Load(context.Background(), dir, "HEAD", "", Options{Git: g})
	}()
	select {
	case <-done:
	case <-time.After(time.Minute):
		t.Fatal("Load did not end")
	}
	if err != nil {
		t.Fatalf("Load: %v; want a torn change set", err)
	}
	if !cs.Torn {
		t.Errorf("not torn, though every list failed on a vanished path")
	}
	if !strings.Contains(strings.Join(cs.Warnings, "\n"), "changed during scan") {
		t.Errorf("no changed-during-scan warning: %q", cs.Warnings)
	}
	if n := g.n.Load(); n != maxScans {
		t.Errorf("git listed %d times, want maxScans (%d)", n, maxScans)
	}
	if n := waits.Load(); n != maxScans-1 {
		t.Errorf("%d pauses, want %d", n, maxScans-1)
	}
}

// A file rewritten shorter as git indexed it (TestConcurrentWriter's
// writer): the same retry.
func TestZZLoadRetryListShortRead(t *testing.T) {
	dir := retryTree(t)
	countWaits(t, nil)
	g := &failingList{GitList: testGit, fail: func(n int) error {
		if n == 1 {
			return treeErr{errors.New("git diff failed (exit 128): error: short read while indexing b.txt.")}
		}
		return nil
	}}
	cs, err := Load(context.Background(), dir, "HEAD", "", Options{Git: g})
	if err != nil || cs.Torn || g.n.Load() != 2 {
		t.Fatalf("Load: %v, torn %v, lists %d; want loaded on the second list", err, cs != nil && cs.Torn, g.n.Load())
	}
}

func TestZZLoadRetryListMaxScansOption(t *testing.T) {
	dir := retryTree(t)
	countWaits(t, nil)
	g := &failingList{GitList: testGit, fail: func(n int) error { return goneErr("b.txt") }}
	cs, err := Load(context.Background(), dir, "HEAD", "", Options{Git: g, MaxScans: 2})
	if err != nil || !cs.Torn {
		t.Fatalf("Load: %v (torn %v); want torn", err, cs != nil && cs.Torn)
	}
	if n := g.n.Load(); n != 2 {
		t.Errorf("git listed %d times, want Options.MaxScans (2)", n)
	}
}

func TestZZLoadRetryListCancelInPause(t *testing.T) {
	dir := retryTree(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	countWaits(t, cancel) // close, or a newer load, during the pause
	g := &failingList{GitList: testGit, fail: func(n int) error { return goneErr("b.txt") }}
	_, err := Load(ctx, dir, "HEAD", "", Options{Git: g})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Load: %v; want the cancel", err)
	}
	if n := g.n.Load(); n != 1 {
		t.Errorf("git listed %d times; want no list after the cancel", n)
	}
}

func TestZZLoadRetryListRealFailureNoRetry(t *testing.T) {
	dir := retryTree(t)
	waits := countWaits(t, nil)
	boom := errors.New("git diff failed (exit 128): fatal: bad object 0123.")
	g := &failingList{GitList: testGit, fail: func(n int) error { return boom }}
	_, err := Load(context.Background(), dir, "HEAD", "", Options{Git: g})
	if err == nil || err.Error() != "git's list of the working tree: "+boom.Error() {
		t.Errorf("Load: %v; want today's error", err)
	}
	if g.n.Load() != 1 || waits.Load() != 0 {
		t.Errorf("lists %d, pauses %d: a real failure is not retried", g.n.Load(), waits.Load())
	}
}

// The folder itself gone: Go's own lower-case words, not git's; no retry.
func TestZZLoadRetryListFolderGoneNoRetry(t *testing.T) {
	dir := retryTree(t)
	waits := countWaits(t, nil)
	g := &failingList{GitList: testGit, fail: func(n int) error {
		_, err := os.Stat(filepath.Join(dir, "no", "such"))
		return err
	}}
	if _, err := Load(context.Background(), dir, "HEAD", "", Options{Git: g}); err == nil {
		t.Fatal("Load succeeded")
	}
	if g.n.Load() != 1 || waits.Load() != 0 {
		t.Errorf("lists %d, pauses %d: want no retry", g.n.Load(), waits.Load())
	}
}

// addRow is git's list with one more row.
type addRow struct {
	GitList
	row WorkRow
}

func (a addRow) List(ctx context.Context, dir, base string, ignored bool) (*WorkList, error) {
	wl, err := a.GitList.List(ctx, dir, base, ignored)
	if err == nil {
		wl.Rows = append(wl.Rows, a.row)
	}
	return wl, err
}

// A folder git could not open because it was removed as git listed
// (TestZZEnoentConcurrentWriterEnds's writer): changed during scan, never
// unreadable.
func TestZZLoadRetryListGoneFolderIsTorn(t *testing.T) {
	dir := retryTree(t)
	g := addRow{testGit, WorkRow{Path: "gone", Status: WorkUnreadable, Detail: "no such file or directory"}}
	cs, err := Load(context.Background(), dir, "HEAD", "", Options{Git: g})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	_, tm := cs.Manifests()
	if e := tm.Entries["gone/"]; e.Type != TypeScanChanged || !cs.Torn {
		t.Errorf("gone/: %+v, torn %v; want changed during scan", e, cs.Torn)
	}
}
