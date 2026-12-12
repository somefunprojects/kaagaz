package front

// recheck: f.sent records the bytes the walk read; gopls reads the disk
// itself a moment later. Once gopls has answered the question after a
// batch, the batch's files are hashed again and those that differ go
// again; after a load, the files whose mtime is later than the walk's
// start go again. The order is forced at the hand-offs: the fake gopls
// holds its definition answer ("hold") and says when the request arrived
// (watchRequests), and the disk is changed in that gap.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
)

const (
	srcW = "package a\n\nfunc W() {}\n" // what the walk reads
	srcG = "package a\n\nfunc G() {}\n" // what gopls reads
)

// sentRig is a repo with x.go, a handle on a fake gopls that has loaded
// it and answered once, and the fake's request feed.
type sentRig struct {
	t    *testing.T
	fk   *fake
	root string
	h    *Handle
	reqs <-chan string
}

func newSentRig(t *testing.T) *sentRig {
	fk := newFake(t)
	root := newRepo(t)
	write(t, filepath.Join(root, "x.go"), "package a\n\nfunc X() {}\n")
	r := &sentRig{t: t, fk: fk, root: root, h: newHooked(t, fk.options()).Handle(root, ModeGopls, nil)}
	r.def(r.snap())
	r.reqs = fk.watchRequests()
	return r
}

func (r *sentRig) x() string { return filepath.Join(r.root, "x.go") }

func (r *sentRig) snap() *workspace.Snapshot { return snapOf(r.t, filepath.Join(r.root, "a.go")) }

func (r *sentRig) def(snap *workspace.Snapshot) {
	r.t.Helper()
	if _, err := r.h.Definition(context.Background(), atCall(r.root), snap); err != nil {
		r.t.Fatalf("Definition: %v", err)
	}
}

// held asks Definition with snap while the fake holds its answer, runs
// between once the request reached the fake (gopls has read the batch),
// then lets the answer go and returns the question's error.
func (r *sentRig) held(ctx context.Context, snap *workspace.Snapshot, between func()) error {
	r.t.Helper()
	r.fk.set("hold", "")
	done := make(chan error, 1)
	go func() { _, err := r.h.Definition(ctx, atCall(r.root), snap); done <- err }()
	r.until("textDocument/definition")
	between()
	r.fk.unset("hold")
	return <-done
}

func (r *sentRig) until(method string) {
	r.t.Helper()
	for end := time.After(20 * time.Second); ; {
		select {
		case m := <-r.reqs:
			if m == method {
				return
			}
		case <-end:
			r.t.Fatalf("no %s in 20 s", method)
		}
	}
}

// asIs is the answer-first check's refusal ("" none).
func (r *sentRig) asIs(snap *workspace.Snapshot) string {
	r.t.Helper()
	_, err := r.h.DefinitionAsIs(context.Background(), atCall(r.root), snap)
	var na *lookup.NotAsIs
	switch {
	case err == nil:
		return ""
	case errors.As(err, &na):
		return na.Why
	}
	return err.Error()
}

// lastBatch is the last didChangeWatchedFiles as changes() spells it, "" none.
func (r *sentRig) lastBatch() string {
	b := r.fk.methods("workspace/didChangeWatchedFiles")
	if len(b) == 0 {
		return ""
	}
	return changes(r.t, b[len(b)-1])
}

func (r *sentRig) batches() int { return len(r.fk.methods("workspace/didChangeWatchedFiles")) }

// wantAgain: with the disk at the walk's bytes again, the answer-first
// check refuses and the next walk-first question sends x.go (as want);
// after that, the table is trusted again.
func (r *sentRig) wantAgain(want string) {
	r.t.Helper()
	snap := r.snap()
	if got := r.asIs(snap); got != "other" {
		r.t.Fatalf("answer-first after gopls read other bytes: refusal %q, want other", got)
	}
	r.def(snap)
	if got := r.lastBatch(); got != want {
		r.t.Fatalf("batch after gopls read other bytes: %q, want %q", got, want)
	}
	n := r.batches()
	if got := r.asIs(snap); got != "" {
		r.t.Fatalf("answer-first once sent again: refusal %q, want none", got)
	}
	r.def(snap)
	if r.batches() != n {
		r.t.Fatalf("a batch with nothing changed: %q", r.lastBatch())
	}
}

// Fails on editor: x.go is never sent again; asIs confirms gopls's G.
func TestRecheckWriteBeforeGoplsReadThenUndo(t *testing.T) {
	r := newSentRig(t)
	write(t, r.x(), srcW)
	snap := r.snap()
	if err := r.held(context.Background(), snap, func() { write(t, r.x(), srcG) }); err != nil {
		t.Fatal(err)
	}
	write(t, r.x(), srcW) // undone: the disk is the walk's bytes again
	r.wantAgain("x.go:2")
}

// No write in the gap: nothing goes again.
func TestRecheckQuietBatchKept(t *testing.T) {
	r := newSentRig(t)
	write(t, r.x(), srcW)
	snap := r.snap()
	if err := r.held(context.Background(), snap, func() {}); err != nil {
		t.Fatal(err)
	}
	n := r.batches()
	if got := r.asIs(snap); got != "" {
		t.Fatalf("answer-first: refusal %q, want none", got)
	}
	r.def(snap)
	if r.batches() != n {
		t.Fatalf("a quiet batch went again: %q", r.lastBatch())
	}
}

// Fails on editor: a file deleted, or unreadable, when gopls read it and
// back at the walk's bytes later is never sent again.
func TestRecheckDeletedOrUnreadableBeforeGoplsRead(t *testing.T) {
	t.Run("deleted", func(t *testing.T) {
		r := newSentRig(t)
		write(t, r.x(), srcW)
		if err := r.held(context.Background(), r.snap(), func() {
			if err := os.Remove(r.x()); err != nil {
				t.Fatal(err)
			}
		}); err != nil {
			t.Fatal(err)
		}
		write(t, r.x(), srcW)
		r.wantAgain("x.go:2")
	})
	t.Run("unreadable", func(t *testing.T) {
		r := newSentRig(t)
		write(t, r.x(), srcW)
		if err := r.held(context.Background(), r.snap(), func() {
			if err := os.Chmod(r.x(), 0); err != nil {
				t.Fatal(err)
			}
		}); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(r.x(), 0o644); err != nil {
			t.Fatal(err)
		}
		r.wantAgain("x.go:2")
	})
	t.Run("deletion sent, file back", func(t *testing.T) {
		r := newSentRig(t)
		if err := os.Remove(r.x()); err != nil {
			t.Fatal(err)
		}
		snap := r.snap()
		if err := r.held(context.Background(), snap, func() { write(t, r.x(), srcG) }); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(r.x()); err != nil {
			t.Fatal(err)
		}
		r.wantAgain("x.go:3") // gopls may hold G: told again it is gone
	})
}

// Fails on editor: a batch written whose question was cut stayed as sent,
// though gopls's read of it is not known to be over.
func TestRecheckCutQuestionSendsBatchAgain(t *testing.T) {
	r := newSentRig(t)
	write(t, r.x(), srcW)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := r.held(ctx, r.snap(), cancel); err == nil {
		t.Fatal("the cut question answered")
	}
	r.wantAgain("x.go:2")
}

// Two questions at once on one folder. The fake answers one request at a
// time, so the second is seen only as in flight (acquired): its send runs
// before or after the first's recheck, and either way x.go goes again.
func TestRecheckTwoQuestionsAtOnce(t *testing.T) {
	r := newSentRig(t)
	write(t, r.x(), srcW)
	snap := r.snap()
	var f *folder
	withLock(&r.h.fr.mu, func() { f = r.h.fr.folders[r.root] })
	var wg sync.WaitGroup
	var err2 error
	if err := r.held(context.Background(), snap, func() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err2 = r.h.Definition(context.Background(), atCall(r.root), snap)
		}()
		for n := 0; n < 2; time.Sleep(time.Millisecond) {
			withLock(&f.r.mu, func() { n = f.inflight })
		}
		write(t, r.x(), srcG)
	}); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if err2 != nil {
		t.Fatal(err2)
	}
	write(t, r.x(), srcW)
	r.wantAgain("x.go:2")
}

// An overlay on the file: answer-first refuses for it; once closed, the
// file goes again.
func TestRecheckOverlayOnFile(t *testing.T) {
	r := newSentRig(t)
	write(t, r.x(), srcW)
	if err := r.h.Open(r.x(), 1, srcG); err != nil {
		t.Fatal(err)
	}
	if err := r.held(context.Background(), r.snap(), func() { write(t, r.x(), srcG) }); err != nil {
		t.Fatal(err)
	}
	write(t, r.x(), srcW)
	if got := r.asIs(r.snap()); got != "unsaved buffer" {
		t.Fatalf("answer-first with an overlay: %q", got)
	}
	if err := r.h.Close(r.x()); err != nil {
		t.Fatal(err)
	}
	r.wantAgain("x.go:1") // unsend forgot it: sent as created
}

// Fails on editor: a branch switched during the folder's first load and
// back is never sent again. Only the file written goes again.
func TestRecheckLoadSweep(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	x := filepath.Join(root, "x.go")
	write(t, x, srcW)
	write(t, filepath.Join(root, "y.go"), "package a\n\nfunc Y() {}\n")
	h := newHooked(t, fk.options()).Handle(root, ModeGopls, nil)
	r := &sentRig{t: t, fk: fk, root: root, h: h, reqs: fk.watchRequests()}
	if err := r.held(context.Background(), r.snap(), func() {
		write(t, x, srcG) // the branch switched while gopls loads
		write(t, x, srcW) // and back
	}); err != nil {
		t.Fatal(err)
	}
	r.wantAgain("x.go:2")
}

// A load whose first question was cut sweeps after the next answer.
func TestRecheckLoadSweepAfterCutFirstQuestion(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	x := filepath.Join(root, "x.go")
	write(t, x, srcW)
	h := newHooked(t, fk.options()).Handle(root, ModeGopls, nil)
	r := &sentRig{t: t, fk: fk, root: root, h: h, reqs: fk.watchRequests()}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := r.held(ctx, r.snap(), func() {
		write(t, x, srcG)
		write(t, x, srcW)
		cancel()
	}); err == nil {
		t.Fatal("the cut question answered")
	}
	if got := r.asIs(r.snap()); got != "gopls loading" {
		t.Fatalf("answer-first before the load's answer: %q", got)
	}
	r.def(r.snap()) // answers; the sweep runs; nothing was sent yet
	r.wantAgain("x.go:2")
}

// gopls restarted between the send and the recheck: the new gopls's table
// is left alone, and its load is not marked swept.
func TestRecheckOtherGopls(t *testing.T) {
	root := newRepo(t)
	write(t, filepath.Join(root, "x.go"), srcW)
	snap := snapOf(t, filepath.Join(root, "a.go"))
	write(t, filepath.Join(root, "x.go"), srcG)
	old, cur := new(goplsclient.Client), new(goplsclient.Client)
	w := snap.Files["x.go"]
	f := &folder{root: root, loaded: cur, sent: map[string]workspace.Blob{"x.go": w}}
	ld := &loadRec{cl: cur, since: time.Now().Add(-time.Hour).UnixNano(), table: map[string]workspace.Blob{"x.go": w}}
	f.load.Store(ld)
	fr := &Front{}
	fr.recheck(f, old, &batch{snap: snap, paths: []string{"x.go"}}, true)
	withLock(&f.mu, f.applyMarks)
	if f.sent["x.go"] != w || f.load.Load() != ld {
		t.Fatalf("another gopls's recheck changed the table: %v, load %v", f.sent, f.load.Load())
	}
	if _, err := fr.asIs(context.Background(), f, cur, snap); !notAsIs(err, "gopls loading") {
		t.Fatalf("answer-first before the load's sweep: %v", err)
	}
	fr.recheck(f, cur, &batch{snap: snap, paths: []string{"x.go"}}, true)
	withLock(&f.mu, f.applyMarks)
	if f.sent["x.go"] != resend || f.load.Load() != nil {
		t.Fatalf("its own recheck: %v, load %v", f.sent, f.load.Load())
	}
}

// A symlink put where the file was, to the bytes the walk read, while
// gopls reads: the walk does not follow it, so its deletion goes next.
func TestRecheckSymlinkAtPath(t *testing.T) {
	r := newSentRig(t)
	write(t, r.x(), srcW)
	write(t, filepath.Join(r.root, "w.txt"), srcW)
	if err := r.held(context.Background(), r.snap(), func() {
		if err := os.Remove(r.x()); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("w.txt", r.x()); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	r.def(r.snap())
	if got := r.lastBatch(); got != "x.go:3" {
		t.Fatalf("batch after x.go became a symlink: %q, want x.go:3", got)
	}
}
