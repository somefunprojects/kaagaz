package embed

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/wire"
)

// Job A (front's ruling 2): restated versions of all tests skipped by name for
// mailbox landing #1 in zz_skips_test.go (63 TestZZTableNoOpen rows, 7 zz
// subtests, and 3 e.create / embed-queue tests).

// Restated from TestZZHydNoOpenCommentAndShowInvalidDoNotOpenWorkspace (4 skipped subtests).
func TestZZHydMailboxRestatedNoOpenCommentAndShowInvalid(t *testing.T) {
	assertNoFile := func(t *testing.T, r *rig, what string) {
		t.Helper()
		if ws := r.ed.cl.ws.Load(); ws == nil || ws.HasFile() {
			t.Fatalf("%s opened a file tab (ws=%v HasFile=%v)", what, ws != nil, ws != nil && ws.HasFile())
		}
		if p := r.ed.State().Path; p != "" || len(r.h.seen(EvOpened)) != 0 {
			t.Fatalf("%s opened tab %q (EvOpened=%d)", what, p, len(r.h.seen(EvOpened)))
		}
	}

	t.Run("comment_missing_lines", func(t *testing.T) {
		r, l := serveNoFile(t, Options{Root: localRoot(t)})
		c, err := dial(t, l, "ws-1", kgzWait)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), kgzWait)
		defer cancel()
		_, err = c.Comment(ctx, wire.CommentRequest{ID: "c1", Ref: wire.Ref{Path: "a.go"}, Body: "hello"})
		if !errors.Is(err, wire.ErrBadRequest) {
			t.Errorf("comment without lines err = %v, want ErrBadRequest", err)
		}
		assertNoFile(t, r, "failing comment without lines")
	})

	t.Run("comment_out_of_range", func(t *testing.T) {
		r, l := serveNoFile(t, Options{Root: localRoot(t)})
		c, err := dial(t, l, "ws-1", kgzWait)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), kgzWait)
		defer cancel()
		_, err = c.Comment(ctx, wire.CommentRequest{ID: "c1", Ref: wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 9999, To: 9999}}, Body: "hello"})
		if err == nil {
			t.Fatal("expected error for out-of-range comment")
		}
		assertNoFile(t, r, "failing out-of-range comment")
	})

	t.Run("show_out_of_range", func(t *testing.T) {
		r, l := serveNoFile(t, Options{Root: localRoot(t)})
		c, err := dial(t, l, "ws-1", kgzWait)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), kgzWait)
		defer cancel()
		_, err = c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 9999, To: 9999}}})
		if err == nil {
			t.Fatal("expected error for out-of-range show")
		}
		assertNoFile(t, r, "failing out-of-range show")
	})

	t.Run("show_refs_mixed_with_missing", func(t *testing.T) {
		r, l := serveNoFile(t, Options{Root: localRoot(t)})
		c, err := dial(t, l, "ws-1", kgzWait)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), kgzWait)
		defer cancel()
		_, err = c.Show(ctx, wire.ShowRequest{
			Kind: wire.ShowRefs,
			Refs: []wire.Ref{
				{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 1}},
				{Path: "missing.go", Lines: &wire.LineRange{From: 1, To: 1}},
			},
		})
		if err == nil {
			t.Fatal("expected error for show --refs with missing file")
		}
		assertNoFile(t, r, "failing show --refs")
	})
}

// Restated from TestZZHyd2NoOpenShowAsTextNonReview (2 skipped subtests).
func TestZZHydMailboxRestatedNoOpenShowAsTextNonReview(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), kgzWait)
	defer cancel()

	t.Run("show_file", func(t *testing.T) {
		r, l := serveNoFile(t, Options{Root: localRoot(t)})
		c, err := dial(t, l, "ws-1", kgzWait)
		if err != nil {
			t.Fatal(err)
		}
		_, earlyErr := c.Show(ctx, wire.ShowRequest{
			Kind:   wire.ShowFile,
			AsText: true,
			Ref:    wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 1}},
		})
		if !errors.Is(earlyErr, wire.ErrBadRequest) {
			t.Errorf("Show(ShowFile, AsText: true) err = %v, want ErrBadRequest", earlyErr)
		}
		if ws := r.ed.cl.ws.Load(); ws == nil || ws.HasFile() || r.ed.State().Path != "" {
			t.Errorf("Show(ShowFile, AsText: true) opened a file tab: %q", r.ed.State().Path)
		}
	})

	t.Run("show_refs", func(t *testing.T) {
		root := localRoot(t)
		r1, l1 := serveNoFile(t, Options{Root: root})
		c1, err := dial(t, l1, "ws-1", kgzWait)
		if err != nil {
			t.Fatal(err)
		}
		r2, l2 := serveNoFile(t, Options{Root: root})
		c2, err := dial(t, l2, "ws-1", kgzWait)
		if err != nil {
			t.Fatal(err)
		}
		r2.open("b.go", Lines{})

		_, earlyErr := c1.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, AsText: true, Text: "plain prose without refs"})
		_, lateErr := c2.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, AsText: true, Text: "plain prose without refs"})
		if !errors.Is(earlyErr, wire.ErrBadRequest) || !errors.Is(lateErr, wire.ErrBadRequest) {
			t.Errorf("Show(ShowRefs, AsText: true): before = %v, after = %v (want both ErrBadRequest)", earlyErr, lateErr)
		}
		if ws := r1.ed.cl.ws.Load(); ws == nil || ws.HasFile() || r1.ed.State().Path != "" {
			t.Errorf("Show(ShowRefs, AsText: true) opened a file tab: %q", r1.ed.State().Path)
		}
	})
}

// Restated from TestZZHydNoOpenResolveSymlinkOutside (1 skipped test).
func TestZZHydMailboxRestatedNoOpenResolveSymlinkOutside(t *testing.T) {
	root := localRoot(t)
	outsideDir := t.TempDir()
	secret := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(secret, []byte("top-secret\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "escape.go")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if err := os.Symlink(filepath.Join(root, "a.go"), filepath.Join(root, "link_in.go")); err != nil {
		t.Fatal(err)
	}

	r, l := serveNoFile(t, Options{Root: root})
	c, err := dial(t, l, "ws-1", kgzWait)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), kgzWait)
	defer cancel()
	early, err := c.Resolve(ctx, wire.ResolveRequest{Refs: []wire.Ref{
		{Path: "escape.go"},
		{Path: "link_in.go"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if ws := r.ed.cl.ws.Load(); ws == nil || ws.HasFile() || r.ed.State().Path != "" {
		t.Fatal("resolve opened a file tab")
	}

	r.open("a.go", Lines{})
	late, err := c.Resolve(ctx, wire.ResolveRequest{Refs: []wire.Ref{
		{Path: "escape.go"},
		{Path: "link_in.go"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for i := range early.Items {
		if early.Items[i].State != late.Items[i].State || early.Items[i].Path != late.Items[i].Path {
			t.Errorf("item %d (%s): before open = %+v, after open = %+v",
				i, early.Items[i].Ref.Path, early.Items[i], late.Items[i])
		}
	}
}

// Restated from TestZZNeon6DoneMarksFateStartsNoNewWriteAfterDone/before_finish_flush:
// finishWork is stalled before reaching b.Flush (by parking session.json in StateDir
// past doneBy) while the marks disk has recovered and no marks write is in flight.
// Done closes with ErrMarksNotWritten, and releasing finishWork starts no new
// marks.json write after Done.
func TestZZHydMailboxRestatedNeon6DoneMarksFateStartsNoNewWriteAfterDone(t *testing.T) {
	t.Run("before_finish_flush", func(t *testing.T) {
		root, dir := stateRoot(t)
		r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
		<-r.ed.ready
		marksPath := filepath.Join(r.ed.state.dir, "marks.json")

		failedOnce := make(chan struct{})
		var failFlag atomic.Bool
		failFlag.Store(true)
		var wroteAfterFail atomic.Int32
		var hookOnce sync.Once
		h := func(p string) error {
			if filepath.Clean(p) != filepath.Clean(marksPath) {
				return nil
			}
			if failFlag.Load() {
				hookOnce.Do(func() { close(failedOnce) })
				return errors.New("simulated disk full")
			}
			wroteAfterFail.Add(1)
			time.Sleep(120 * time.Millisecond)
			return nil
		}
		revStoreWriteHook.Store(&h)
		entered, releaseSession := park(t, r.ed.state.dir, "session.json")
		t.Cleanup(func() {
			releaseSession()
			<-r.ed.Done()
			revStoreWriteHook.Store(nil)
			reviewdoc.NewFileStore(marksPath).Flush(10 * time.Second)
		})

		if err := r.ed.marks.Put(reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x77}, Title: "failed-first"}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-failedOnce:
		case <-time.After(5 * time.Second):
			t.Fatal("premise: initial marks write never ran")
		}
		time.Sleep(80 * time.Millisecond)
		if _, err := os.Stat(marksPath); err == nil {
			t.Fatal("premise: marks.json should not exist after failed write")
		}

		// Disk is healthy again, and no marks write is in flight.
		failFlag.Store(false)

		closeOK(t, r.ed)
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("premise: session.json write in finishWork never entered")
		}
		select {
		case <-r.ed.Done():
		case <-time.After(10 * time.Second):
			t.Fatal("Done never closed")
		}
		if _, err := os.Stat(marksPath); err == nil {
			t.Fatal("premise: marks.json already existed at Done")
		}
		if err := r.ed.Err(); !errors.Is(err, ErrMarksNotWritten) {
			t.Fatalf("Err() at Done = %v, want ErrMarksNotWritten", err)
		}

		// Release finishWork's stall after Done: resuming finishWork must not
		// start a new marks.json write after Done.
		releaseSession()
		deadline := time.Now().Add(600 * time.Millisecond)
		for time.Now().Before(deadline) {
			if wroteAfterFail.Load() > 0 {
				t.Fatalf("started a new marks.json write after Done (count=%d)", wroteAfterFail.Load())
			}
			if _, err := os.Stat(marksPath); err == nil {
				t.Fatalf("marks.json appeared after Done (count=%d)", wroteAfterFail.Load())
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
}

type panicFlushMarks struct {
	reviewdoc.Behind
	unwritten func() error
}

func (p panicFlushMarks) Flush(time.Duration) error {
	panic("marks flush boom")
}

func (p panicFlushMarks) Unwritten() error {
	return p.unwritten()
}

// Restated from TestZZNeonDonePanicInClosesWorkLeaksStateDirAndOmitsErr:
// a panic inside Close's work (finishWork) must still report ErrStopped and
// ErrMarksNotWritten, close Done, and release StateDir so a second Editor on
// the same StateDir opens immediately and owns StateDir.
func TestZZHydMailboxRestatedNeonDonePanicInClosesWorkLeaksStateDirAndOmitsErr(t *testing.T) {
	hcLax(t)
	loadbudget.Watch(t)
	root, dir := stateRoot(t)
	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	<-ed.ready

	marksPath := filepath.Join(ed.state.dir, "marks.json")
	releaseMarks := make(chan struct{})
	var relOnce sync.Once
	h := func(p string) error {
		if filepath.Clean(p) == filepath.Clean(marksPath) {
			<-releaseMarks
		}
		return nil
	}
	revStoreWriteHook.Store(&h)
	t.Cleanup(func() {
		relOnce.Do(func() { close(releaseMarks) })
		revStoreWriteHook.Store(nil)
		reviewdoc.NewFileStore(marksPath).Flush(10 * time.Second)
		holders.Lock()
		key := stateKey(ed.state.dir)
		stillHeld := holders.m[key] == ed.hold
		holders.Unlock()
		if stillHeld {
			ed.state.release()
		}
	})
	if err := ed.marks.Put(reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x88}, Title: "unflushed"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)

	// Inject a panic directly inside finishWork's Flush step.
	if b, ok := ed.marks.(reviewdoc.Behind); ok {
		u, hasU := ed.marks.(interface{ Unwritten() error })
		if !hasU {
			t.Fatal("premise: ed.marks does not implement Unwritten")
		}
		ed.marks = panicFlushMarks{Behind: b, unwritten: u.Unwritten}
	} else {
		t.Fatal("premise: ed.marks does not implement reviewdoc.Behind")
	}

	closeOK(t, ed)
	select {
	case <-ed.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("Done never closed after panic in Close's work")
	}

	gotErr := ed.Err()
	if !errors.Is(gotErr, ErrStopped) {
		t.Errorf("panic in Close's work, yet Err() = %v (want ErrStopped)", gotErr)
	}
	if !errors.Is(gotErr, ErrMarksNotWritten) {
		t.Errorf("marks were not flushed after panic in Close's work, yet Err() = %v (want ErrMarksNotWritten)", gotErr)
	}

	start := time.Now()
	ed2, err := newEditor(Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond}, m.make)
	took := time.Since(start)
	if err != nil {
		t.Fatalf("second newEditor: %v", err)
	}
	t.Cleanup(func() {
		ed2.CloseDiscard()
		<-ed2.Done()
	})
	if took > loadbudget.Budget(200*time.Millisecond) || ed2.state == nil {
		t.Errorf("second New after Done took %v with state=%v (StateDir leaked by panic in Close's work)", took, ed2.state != nil)
	}
}

// Restated from TestZZSlowLoadReview2SupersededAfterReadLeavesOpeningNote:
// an Open superseded after its read landed and its Show was posted (before
// that Frame runs) must still clear its "opening b.go…" note when a newer
// Open shows c.go.
func TestZZHydMailboxRestatedSlowLoadReview2SupersededAfterReadLeavesOpeningNote(t *testing.T) {
	st := &gatedReadStore{
		memStore: newMemStore(map[string]string{"/mem/ws/a.go": sample, "/mem/ws/b.go": "package b\n", "/mem/ws/c.go": "package c\n"}),
		slow:     "/mem/ws/b.go", release: make(chan struct{}),
	}
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("c.go", Lines{})
	r.open("a.go", Lines{})
	if err := r.ed.Open("b.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the opening note", func() bool { return strings.Contains(r.message(), "opening b.go") })
	waitFor(t, "b.go's read to start", func() bool { return r.ed.cl.ws.Load().Loading() })

	missed := ""
	spin := func(what string, cond func() bool) bool {
		for end := time.Now().Add(5 * time.Second); !cond(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				missed = what
				return false
			}
		}
		return true
	}

	// On the UI goroutine, pump Frame so b.go's land runs in runJobs, then wait
	// briefly for open()'s goroutine to post b.go's Show into ws.posted before
	// opening c.go (whose Show posts after b.go's in the same queue, so the next
	// Frame drains both).
	r.sf.on(func(c port.Client, h port.Host) {
		ws := r.ed.cl.ws.Load()
		close(st.release)
		if !spin("b.go's tab", func() bool {
			c.Frame(h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 900, Y: 700}, Scale: 2}, &testCanvas{}, testShaper{W: 8})
			return !ws.Loading()
		}) {
			return
		}
		time.Sleep(15 * time.Millisecond) // let open() post b.go's o.Show to ws.posted
		if err := r.ed.Open("c.go", Lines{}); err != nil {
			missed = err.Error()
			return
		}
		time.Sleep(15 * time.Millisecond) // let open() post c.go's o.Show to ws.posted
	})
	if missed != "" {
		t.Fatalf("set-up: waited in vain for %s", missed)
	}
	waitFor(t, "c.go shown", func() bool { return r.shown() == "c.go" })
	r.settle()
	if m := r.message(); strings.Contains(m, "opening b.go") {
		t.Fatalf("c.go is shown and the strip still says %q", m)
	}
}
