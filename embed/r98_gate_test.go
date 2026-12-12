package embed

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// R97 and R98 (owner's front rulings, 2026-11-26), embed's side: one gate
// for the view's input, embed's jobs and the workspace's deliveries.

// A job of embed's (a host call's, the session's, an Open's Show) that
// arrives after a Close or Sleep decided is dropped whole: it never runs.
func TestR98EmbedJobAfterTheDecisionIsDropped(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("b.go", Lines{From: 1, To: 1})
	r.settle()
	cl := r.ed.cl
	n, ok := cl.look()
	if !ok || !cl.shut(n) {
		t.Fatal("premise: the decision was not made")
	}
	defer cl.gate.Store(0)
	ran, dropped := make(chan struct{}, 1), make(chan struct{}, 1)
	cl.doOrDrop(func(port.Host, *ui.Workspace) { ran <- struct{}{} }, func() { dropped <- struct{}{} })
	select {
	case <-ran:
		t.Fatal("a job ran after the decision")
	case <-dropped:
	case <-time.After(2 * time.Second):
		t.Fatal("the job was neither run nor dropped")
	}
}

// A multi-file apply holds the gate: Close waits for it (R105's bound),
// says what it waited for if it did not end, and passes once it has.
func TestR98EmbedCloseWaitsForAHold(t *testing.T) {
	old := inputWait.Load()
	inputWait.Store(int64(100 * time.Millisecond))
	defer inputWait.Store(old)
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("b.go", Lines{From: 1, To: 1})
	r.settle()
	release, ok := r.ed.cl.gate.g.Hold("renaming Foo to Bar")
	if !ok {
		t.Fatal("premise: hold refused")
	}
	err := r.ed.Close()
	if !errors.Is(err, ErrInputStuck) || !strings.Contains(err.Error(), "renaming Foo to Bar") {
		release()
		t.Fatalf("Close during a multi-file apply: %v", err)
	}
	release()
	if err := r.ed.Close(); err != nil {
		t.Fatalf("Close after the apply: %v", err)
	}
	<-r.ed.Done()
}

// R97: RequestClose during a save: the modal says it is saving and waits;
// once saved the close goes on by itself.
func TestR97EmbedRequestCloseWaitsForTheSave(t *testing.T) {
	base := newMemStore(map[string]string{"/mem/ws/a.go": sample})
	entered, release := make(chan struct{}, 1), make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(release) }) }
	defer open()
	st := &hookStore{memStore: base, onReplace: func(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return base.Replace(ctx, name, expect, h, content, o)
	}}
	outcomes := make(chan CloseOutcome, 4)
	r := newRig(t, Options{Root: "/mem/ws", Store: st, OnCloseOutcome: func(o CloseOutcome) { outcomes <- o }})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// typed\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	r.sf.spec("cmd-S")
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: the save never reached the store")
	}
	if err := r.ed.Close(); !errors.Is(err, ErrUnsaved) {
		t.Fatalf("Close during the save: %v", err)
	}
	r.ed.RequestClose()
	if !revh13WaitModal(t, r, true) {
		open()
		t.Fatal("the modal did not open")
	}
	var text string
	revh13OnWS(r, func(ws *ui.Workspace) { text = ws.ModalText() })
	if !strings.HasPrefix(text, "Saving a.go…") {
		t.Errorf("modal %q", text)
	}
	open()
	select {
	case o := <-outcomes:
		if o.Kind != ClosedSaved {
			t.Fatalf("outcome %+v", o)
		}
	case <-time.After(5 * time.Second):
		r.ed.CloseDiscard()
		t.Fatal("the close did not go on once saved")
	}
	<-r.ed.Done()
	if got := base.get("/mem/ws/a.go"); !strings.HasPrefix(got, "// typed\n") {
		t.Errorf("on disk %q", got)
	}
}

// readHoldStore holds every Read of the store made while when() is true,
// until release; reached closes at the first. Every one, not the first
// only: a look that checked "nothing in flight" just before the merge
// started reads while the merge runs, and holding that read alone let the
// merge go on and end, so Close found the file clean and closed (1 in 60
// under load, 2026-11-27: the five failures in 300 were the five holds of a
// read that was not the merge's).
type readHoldStore struct {
	*memStore
	when    atomic.Pointer[func() bool]
	once    sync.Once
	reached chan struct{}
	release chan struct{}
}

func (s *readHoldStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if fn := s.when.Load(); fn != nil && (*fn)() {
		s.once.Do(func() { close(s.reached) })
		<-s.release
	}
	return s.memStore.Read(ctx, name)
}

// An agent's change on disk being merged into a clean file is not unsaved:
// State and Unsaved say nothing, Close waits (transient, never ErrUnsaved
// naming the file), and the close goes ahead once the merge has ended.
// (Cause of the TestExternalChangeLocalIsNoticed flake: Dirty counted the
// merge's flight.)
func TestR98MergeIntoACleanFileIsNotUnsaved(t *testing.T) {
	base := newMemStore(map[string]string{"/mem/ws/a.go": sample})
	st := &readHoldStore{memStore: base, reached: make(chan struct{}), release: make(chan struct{})}
	var once sync.Once
	open := func() { once.Do(func() { close(st.release) }) }
	defer open()
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{})
	r.settle()
	var doc *view.Document
	revh13OnWS(r, func(ws *ui.Workspace) { doc = ws.DocumentOf("a.go") })
	merging := func() bool { return doc.CloseState().Flight == view.FlightMerge }
	st.when.Store(&merging)
	base.set("/mem/ws/a.go", sample+"// agent\n")
	r.ed.FileChanged("a.go")
	select {
	case <-st.reached:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: the merge never read the file")
	}
	if s := r.ed.State(); s.Dirty || s.Unsaved != 0 {
		t.Errorf("an agent's change being merged made the clean file unsaved: %+v", s)
	}
	if u := r.ed.Unsaved(); len(u) != 0 {
		t.Errorf("Unsaved %v during the merge", u)
	}
	old := inputWait.Load()
	inputWait.Store(int64(100 * time.Millisecond))
	err := r.ed.Close()
	inputWait.Store(old)
	if err == nil || errors.Is(err, ErrUnsaved) || !errors.Is(err, ErrInputStuck) || !strings.Contains(err.Error(), "reading a.go from disk") {
		t.Errorf("Close during the merge: %v (want it to wait, then say so; never unsaved)", err)
	}
	open()
	waitFor(t, "the agent's edit", func() bool { return strings.HasSuffix(r.text(), "// agent\n") })
	deadline := time.Now().Add(5 * time.Second)
	for err := r.ed.Close(); err != nil; err = r.ed.Close() {
		if time.Now().After(deadline) {
			t.Fatalf("Close after the merge: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	<-r.ed.Done()
}

// The h13 model's shortest failing case (seed 1, full mode, on editor
// 814a2d81 too): a save hangs, the person types, closes the tab with
// Discard all, then types again. The word typed after the discard must
// reach its file's document (E): new text, owed like any other, which no
// earlier save, hung or not, may swallow. The cause was the tab's modal:
// busy ("Discarding…") up to its bound behind the hung save, then left up
// after the discard timed out, taking every key. Fixed: Discard all over a
// save under way answers at once and the tab lets go of the document.
// Bisected (manager, 2026-11-26): the loss began at fcb09bc4 (keys-modal
// R95); its parent 347019b2 is good.
func TestH13TypedAfterDiscardOverHungSaveKept(t *testing.T) {
	ops := []h13Op{{"hang", "a.go"}, {"save", "a.go"}, {"type", "a.go"}, {"discard", "a.go"}, {"type", "a.go"}}
	for run := range 3 {
		if at, err := h13Play(t, ops); err != nil {
			t.Fatalf("run %d, step %d (%s): %v", run, at, ops[at], err)
		}
	}
}
