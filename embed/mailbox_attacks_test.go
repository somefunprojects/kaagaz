package embed

// Mailbox landing #1: the design review's attacks 2-9 (notes/reviews/
// design-mailbox-6.1.md §4) as tests. Attack 1 is mailbox_test.go; 5 is
// zz_hyd_noopen_send's (Send racing the first Open, a failing reopen); 9's
// focus half (c.met) is zz_h6_restart_focus_test.go.

import (
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// olderHoldsStateDir makes an editor of dir whose Close's session write is
// parked: a New of dir after it returns before its load (e.ready) until
// release is called.
func olderHoldsStateDir(t *testing.T, root, dir string) (release func()) {
	t.Helper()
	r1 := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	r1.open("c.go", Lines{})
	r1.settle()
	entered, release := park(t, r1.ed.state.dir, "session.json")
	closeOK(t, r1.ed)
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("premise: the older editor's session write never began")
	}
	waitDone(t, r1.ed)
	t.Cleanup(release)
	return release
}

func outcomes(r *rig, path string) (opened, failed int) {
	for _, e := range r.h.seen(EvOpened) {
		if e.Path == path {
			opened++
		}
	}
	for _, e := range r.h.seen(EvOpenFailed) {
		if e.Path == path {
			failed++
		}
	}
	return
}

// Attack 2: Opens between New and ready, while an older editor holds
// StateDir, keep R96's order: each one outcome, tabs in the order called,
// the last asked shown.
func TestMailboxOpensBeforeReadyKeepOrder(t *testing.T) {
	root, dir := stateRoot(t)
	release := olderHoldsStateDir(t, root, dir)
	r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	select {
	case <-r.ed.ready:
		t.Fatal("premise: ready before the older editor let go of StateDir")
	default:
	}
	for _, p := range []string{"a.go", "b.go"} {
		if err := r.ed.Open(p, Lines{}); err != nil {
			t.Fatal(err)
		}
	}
	release()
	waitFor(t, "both outcomes", func() bool {
		a, _ := outcomes(r, "a.go")
		b, _ := outcomes(r, "b.go")
		return a+b == 2
	})
	r.reopened()
	r.settle()
	for _, p := range []string{"a.go", "b.go"} {
		if o, f := outcomes(r, p); o != 1 || f != 0 {
			t.Errorf("%s: %d EvOpened, %d EvOpenFailed, want one EvOpened", p, o, f)
		}
	}
	if s := r.shown(); s != "b.go" {
		t.Errorf("shown %q, want b.go (asked last)", s)
	}
	tabs := tabPaths(r.tabs())
	if ia, ib := slices.Index(tabs, "a.go"), slices.Index(tabs, "b.go"); ia < 0 || ib < ia {
		t.Errorf("tabs %v: want a.go before b.go", tabs)
	}
}

// Attack 3: Close before New's load ends (an older editor holds StateDir):
// Done comes without waiting for it, the Open asked meanwhile has no
// outcome but the Close, and no workspace is left live with flights.
func TestMailboxCloseBeforeReady(t *testing.T) {
	root, dir := stateRoot(t)
	release := olderHoldsStateDir(t, root, dir)
	r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	if err := r.ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	closeOK(t, r.ed)
	select {
	case <-r.ed.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done waited for the older editor")
	}
	release()
	time.Sleep(200 * time.Millisecond) // anything the load or a flight would still do
	if o, f := outcomes(r, "a.go"); o+f != 0 {
		t.Errorf("an event after Close: %d EvOpened, %d EvOpenFailed", o, f)
	}
	if ws := r.ed.cl.ws.Load(); ws != nil && ws.Loading() {
		t.Error("the workspace still reads a file after Done")
	}
}

// Attack 4: a batch the last run sealed and did not send goes out with no
// file open (front's ruling 1: a host may see a batch before EvOpened).
// (One held behind a batch whose delivery is uncertain stays held, file or
// not: R105.)
func TestMailboxSealedBatchGoesOutWithNoFileOpen(t *testing.T) {
	book := r101Book(t)
	r := newRig(t, Options{Root: localRoot(t), Book: book})
	waitFor(t, "the sealed batch delivered", func() bool { return len(r.h.delivered()) == 1 })
	if o, f := len(r.h.seen(EvOpened)), len(r.h.seen(EvOpenFailed)); o+f != 0 {
		t.Fatalf("premise: a file was opened (%d, %d)", o, f)
	}
	// The outbox starts in ui.NewEmpty and may call Deliver before embed
	// installs the workspace (cl.ws): ready closes after that install.
	select {
	case <-r.ed.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("the workspace was never made")
	}
	if ws := r.ed.cl.ws.Load(); ws == nil || ws.HasFile() {
		t.Fatal("premise: a file tab")
	}
	if b := r.h.delivered()[0]; len(b.Items) != 1 || b.Items[0].Body != "why" {
		t.Fatalf("delivered %+v", b)
	}
	r.state("its delivery in State", func(s State) bool { return s.Batches == 1 && s.Last.Delivery != comments.Sealed })
}

// Attack 6: the host's Book let go by the editor before while this one
// already holds a stand-in and comments on its first file: every draft
// once, none lost.
func TestMailboxAdoptBookRacingTheFirstFile(t *testing.T) {
	for i := range 4 {
		root := localRoot(t)
		canon, err := comments.Canonical(root)
		if err != nil {
			t.Fatal(err)
		}
		book, err := comments.OpenWorkspace(canon, comments.PerUser{Dir: t.TempDir()}, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { book.Close() })
		a := newRig(t, Options{Root: root, Book: book})
		a.comment("a.go", Lines{From: 3, To: 3}, "from a")
		closeOK(t, a.ed)
		b := newRig(t, Options{Root: root, Book: book})
		if i%2 == 1 {
			waitDone(t, a.ed) // the adoption first, then the file
		}
		b.comment("b.go", Lines{From: 1, To: 1}, "from b")
		waitDone(t, a.ed)
		b.state("both drafts", func(s State) bool { return s.Drafts == 2 })
		b.settle()
		closeOK(t, b.ed)
		waitDone(t, b.ed)
		var bodies []string
		for _, d := range book.Draft() {
			bodies = append(bodies, d.Body)
		}
		slices.Sort(bodies)
		if !slices.Equal(bodies, []string{"from a", "from b"}) {
			t.Fatalf("run %d: the Book's drafts %q, want each once", i, bodies)
		}
	}
}

// Attack 7: the placeholder takes no keys, keeps no session tab, and the
// strip says nothing of a file.
func TestMailboxPlaceholderTakesNothing(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	<-r.ed.ready
	r.ed.Focus()
	r.typeOK("typed into nothing")
	r.sf.key(port.KeyEnter, 0)
	r.sf.key(port.KeyBackspace, 0)
	r.settle()
	if s := r.ed.State(); s.Path != "" || s.Dirty || s.Unsaved != 0 {
		t.Fatalf("with no file: %+v", s)
	}
	if ws := r.ed.cl.ws.Load(); ws == nil || ws.HasFile() || len(ws.Dirty()) != 0 {
		t.Fatal("the placeholder became a file")
	}
	closeOK(t, r.ed)
	waitDone(t, r.ed)
	if s := sessionOf(t, dir); len(s.Tabs) != 0 {
		t.Fatalf("session tabs %+v, want none", s.Tabs)
	}
}

// Attack 8 (R100): ui's drain checks the editor's stop per job: a job
// after one that panicked is dropped (its onDrop), never run.
func TestMailboxJobAfterAPanicIsDropped(t *testing.T) {
	was := strict.Load()
	strict.Store(false)
	t.Cleanup(func() { strict.Store(was) })
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})
	var ran, dropped atomic.Bool
	r.sf.on(func(port.Client, port.Host) { // both in one drain: posted with no frame between
		r.ed.cl.do(func(port.Host, *ui.Workspace) { panic("job boom") })
		r.ed.cl.doOrDrop(func(port.Host, *ui.Workspace) { ran.Store(true) }, func() { dropped.Store(true) })
	})
	r.settle()
	if ran.Load() || !dropped.Load() {
		t.Fatalf("after a panicking job: ran %v, dropped %v (want dropped)", ran.Load(), dropped.Load())
	}
	if !errors.Is(r.ed.Err(), ErrStopped) {
		t.Fatalf("Err %v, want ErrStopped", r.ed.Err())
	}
}

// Attack 9 (c.early): a key pressed before the session's first file lands
// is the person's: the keys stay where they are, the session's side with
// the keys is not put back over it.
func TestMailboxEarlyKeyKeepsTheKeysSide(t *testing.T) {
	gate := make(chan struct{})
	st := &fileGateStore{memStore: newMemStore(map[string]string{"/mem/ws/a.go": sample}),
		gates: map[string]chan struct{}{"/mem/ws/a.go": gate}, read: map[string]chan struct{}{}}
	dir := mailboxStateDir(t)
	putRawSession(t, dir, `{"version":1,"sides":[{"tabs":[{"path":"a.go","line":3}],"active":0}],"focus":1,"review":true}`)
	r := newRig(t, Options{Root: "/mem/ws", Store: st, StateDir: dir})
	<-r.ed.ready
	r.sf.key(port.KeyDown, 0) // before any file
	close(gate)
	r.reopened()
	r.settle()
	if k := r.keysSide(); k != 0 {
		t.Fatalf("keys side %d after an early key, want 0 (the session's 1 not put back)", k)
	}
}
