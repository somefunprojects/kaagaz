package embed

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestHyd5NewStateDirNoListOrEvalSymlinks checks Claim (1) (R102):
// New never lists a directory or calls EvalSymlinks on the host thread,
// including when StateDir does not exist yet or is a symlink; and
// openMarks uses the already-resolved StateDir.
func TestHyd5NewStateDirNoListOrEvalSymlinks(t *testing.T) {
	if !diskguard.Armed() {
		t.Skip("the guard is armed in TestMain")
	}
	checkNoList := func(t *testing.T, root, state string) *Editor {
		t.Helper()
		diskguard.Take()
		const mark = "New (TestHyd5NewStateDirNoListOrEvalSymlinks)"
		var ed *Editor
		var err error
		fm := &fakeMaker{}
		h := &host{t: t}
		done := diskguard.UI(mark)
		diskguard.Allow(func() {
			ed, err = newEditor(Options{Root: root, StateDir: state, Deliver: h.deliver, OnEvent: h.onEvent}, fm.make)
		})
		done()
		hits := diskguard.Take()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			r95Close(ed)
			<-ed.Done()
		})
		for _, hit := range hits {
			switch {
			case hit.In != mark:
				t.Errorf("disk call under another mark: %s %s inside %s\n%s", hit.Op, hit.Path, hit.In, hit.Stack)
			case hit.Op == "readdir" || hit.Op == "walk" || hit.Op == "evalsymlinks":
				t.Errorf("New lists or evals symlinks on host thread: %s %s\n%s", hit.Op, hit.Path, hit.Stack)
			case hit.Op == "glob":
				t.Errorf("New globs on host thread: %s %s\n%s", hit.Op, hit.Path, hit.Stack)
			}
		}
		return ed
	}

	t.Run("missing_statedir", func(t *testing.T) {
		root := localRoot(t)
		state := filepath.Join(t.TempDir(), "nested", "missing", "state")
		checkNoList(t, root, state)
	})

	t.Run("symlink_statedir_local", func(t *testing.T) {
		root := localRoot(t)
		base := t.TempDir()
		realDir := filepath.Join(base, "real")
		if err := os.Mkdir(realDir, 0o700); err != nil {
			t.Fatal(err)
		}
		linkDir := filepath.Join(base, "link")
		if err := os.Symlink(realDir, linkDir); err != nil {
			t.Fatal(err)
		}
		ed := checkNoList(t, root, linkDir)
		want, err := filepath.EvalSymlinks(realDir)
		if err != nil {
			t.Fatal(err)
		}
		if ed.state == nil || ed.state.dir != want {
			t.Fatalf("state.dir = %v, want resolved %q", ed.state, want)
		}
	})

	// Non-local editor (Options.Store != nil) with a symlink StateDir:
	// stateDir skips StateOutside when !local, so openMarks receives the
	// unresolved symlink path and OpenResolvedFileStore keys the writer by
	// the symlink instead of the real path. Sleep on linkDir then New on
	// realDir while a write is stuck misses the first session's marks.
	t.Run("symlink_statedir_nonlocal_sleep_then_new", func(t *testing.T) {
		base := t.TempDir()
		realDir := filepath.Join(base, "real")
		if err := os.Mkdir(realDir, 0o700); err != nil {
			t.Fatal(err)
		}
		linkDir := filepath.Join(base, "link")
		if err := os.Symlink(realDir, linkDir); err != nil {
			t.Fatal(err)
		}
		st := newMemStore(map[string]string{"/mem/ws/a.go": "package a\n"})
		release := make(chan struct{})
		var once sync.Once
		h := func(p string) error {
			<-release
			return nil
		}
		revStoreWriteHook.Store(&h)
		t.Cleanup(func() {
			once.Do(func() { close(release) })
			revStoreWriteHook.Store(nil)
			reviewdoc.NewFileStore(filepath.Join(realDir, "marks.json")).Flush(5 * time.Second)
			reviewdoc.NewFileStore(filepath.Join(linkDir, "marks.json")).Flush(5 * time.Second)
		})

		r1 := newRig(t, Options{Root: "/mem/ws", Store: st, StateDir: linkDir, CloseWait: 100 * time.Millisecond})

		mk := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x51}, Title: "via-link"}
		if err := r1.ed.marks.Put(mk); err != nil {
			t.Fatal(err)
		}
		if err := r1.ed.Sleep(); err != nil {
			t.Fatalf("Sleep: %v", err)
		}
		<-r1.ed.Done()

		r2 := newRig(t, Options{Root: "/mem/ws", Store: st, StateDir: realDir})
		t.Cleanup(func() {
			once.Do(func() { close(release) })
			_ = closeEd(r2.ed)
			<-r2.ed.Done()
		})
		got, err := r2.ed.marks.Marks("s")
		if err != nil {
			t.Fatalf("Marks: %v", err)
		}
		if len(got) != 1 || got[0].Title != "via-link" {
			t.Fatalf("Marks after Sleep(linkDir) -> New(realDir) = %+v, want mark %q", got, mk.Title)
		}
	})
}

func resolvedMarksPath(t *testing.T, dir string) string {
	t.Helper()
	parent, err := filepath.EvalSymlinks(filepath.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(parent, filepath.Base(dir), "marks.json")
}

// TestHyd5CloseOrSleepBeforeLoadReportsErrMarksNotWritten checks Claim (2):
// Close immediately after New (before load) and Sleep during load report
// ErrMarksNotWritten for any CloseWait when marks are unwritten.
func TestHyd5CloseOrSleepBeforeLoadReportsErrMarksNotWritten(t *testing.T) {
	t.Run("close_immediately_after_new_while_prev_releasing", func(t *testing.T) {
		t.Skip("superseded (manager, 2026-11-26): Err() reports this editor's own unwritten marks; an editor closed before it loaded made none; the first editor reports its own loss")
		root, dir := stateRoot(t)
		marksPath := resolvedMarksPath(t, dir)

		r1 := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})

		inWrite := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		var hooked sync.Once
		h := func(p string) error {
			if filepath.Clean(p) == filepath.Clean(marksPath) {
				hooked.Do(func() { close(inWrite) })
				<-release
			}
			return nil
		}
		revStoreWriteHook.Store(&h)
		t.Cleanup(func() {
			once.Do(func() { close(release) })
			revStoreWriteHook.Store(nil)
			reviewdoc.NewFileStore(marksPath).Flush(10 * time.Second)
		})

		if err := r1.ed.marks.Put(reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x52}, Title: "stuck"}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-inWrite:
		case <-time.After(5 * time.Second):
			t.Fatal("timeout waiting for marks write hook")
		}

		if err := closeEd(r1.ed); err != nil {
			t.Fatal(err)
		}
		// Give r1's Close a moment to mark holders closing, then New r2 while r1
		// is still releasing (storeWriteHook holds r1 past handNow).
		time.Sleep(10 * time.Millisecond)

		// Second New hits errHanding (ed1 still holds StateDir past handNow),
		// so ed2 is still loading when Close is called immediately.
		r2 := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
		if err := closeEd(r2.ed); err != nil {
			t.Fatal(err)
		}
		select {
		case <-r2.ed.Done():
		case <-time.After(3 * time.Second):
			t.Fatal("ed2.Done did not close within bound")
		}
		if err := r2.ed.Err(); !errors.Is(err, ErrMarksNotWritten) {
			t.Fatalf("ed2.Err() = %v, want ErrMarksNotWritten", err)
		}
	})

	t.Run("sleep_during_load_with_unwritten_marks", func(t *testing.T) {
		root, dir := stateRoot(t)
		marksPath := resolvedMarksPath(t, dir)

		release := make(chan struct{})
		var once sync.Once
		h := func(p string) error {
			if filepath.Clean(p) == filepath.Clean(marksPath) {
				<-release
			}
			return nil
		}
		revStoreWriteHook.Store(&h)
		t.Cleanup(func() {
			once.Do(func() { close(release) })
			revStoreWriteHook.Store(nil)
			reviewdoc.NewFileStore(marksPath).Flush(10 * time.Second)
		})

		// Queue an unwritten mark on StateDir's store before New.
		st := reviewdoc.NewFileStore(marksPath)
		if err := st.Put(reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x53}, Title: "queued"}); err != nil {
			t.Fatal(err)
		}

		fm := &fakeMaker{}
		hs := &host{t: t}
		ed, err := newEditor(Options{Root: root, StateDir: dir, CloseWait: 20 * time.Millisecond, Deliver: hs.deliver, OnEvent: hs.onEvent}, fm.make)
		if err != nil {
			t.Fatal(err)
		}
		// Call Sleep immediately during load (before ready).
		if err := ed.Sleep(); err != nil {
			t.Fatalf("Sleep during load: %v", err)
		}
		select {
		case <-ed.Done():
		case <-time.After(3 * time.Second):
			t.Fatal("Done did not close within bound")
		}
		if err := ed.Err(); !errors.Is(err, ErrMarksNotWritten) {
			t.Fatalf("Err() after Sleep during load = %v, want ErrMarksNotWritten", err)
		}
	})
}

// TestHyd5WriterPanicInEmbedDoesNotCrash checks Claim (3) in embed:
// a panic in the marks writer does not crash the host or wedge Close.
func TestHyd5WriterPanicInEmbedDoesNotCrash(t *testing.T) {
	root, dir := stateRoot(t)
	marksPath := resolvedMarksPath(t, dir)

	r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 200 * time.Millisecond})

	var panicked atomic.Bool
	h := func(p string) error {
		if filepath.Clean(p) == filepath.Clean(marksPath) && !panicked.Swap(true) {
			panic("injected writer panic")
		}
		return nil
	}
	revStoreWriteHook.Store(&h)
	t.Cleanup(func() {
		revStoreWriteHook.Store(nil)
		reviewdoc.NewFileStore(marksPath).Flush(5 * time.Second)
	})

	if err := r.ed.marks.Put(reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x55}, Title: "panic-mark"}); err != nil {
		t.Fatal(err)
	}
	if err := closeEd(r.ed); err != nil {
		t.Fatal(err)
	}
	select {
	case <-r.ed.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done did not close")
	}
	if err := r.ed.Err(); err != nil && !errors.Is(err, ErrMarksNotWritten) && !strings.Contains(err.Error(), "internal error") {
		t.Fatalf("unexpected Err: %v", err)
	}
}
