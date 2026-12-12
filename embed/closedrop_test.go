package embed

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// The close model's piece 1 (notes/design/2026-12-10-close-model.md): the
// close prompt's Discard all belongs to the close request. It ends the
// prompt in its own delivery and reads no file; the close then goes
// through over every named file whose revision has not moved; otherwise
// the prompt returns, and every file still holds its text.

// dropRig is two unsaved files, a.go and b.go, behind a store whose reads
// and writes are counted (and a.go's writes may hang).
type dropRig struct {
	*rig
	st       *dropStore
	outcomes chan CloseOutcome
	docs     map[string]*view.Document
}

type dropStore struct {
	*memStore
	reads    atomic.Int32
	replaces atomic.Int32
	mu       sync.Mutex
	hangA    chan struct{} // a.go's writes wait for it when set
	enteredA chan struct{}
	readGate chan struct{} // a.go's reads wait for it when set
}

func (s *dropStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	s.reads.Add(1)
	s.mu.Lock()
	g := s.readGate
	s.mu.Unlock()
	if g != nil && strings.HasSuffix(name, "/a.go") {
		<-g
	}
	return s.memStore.Read(ctx, name)
}

func (s *dropStore) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error) {
	s.replaces.Add(1)
	s.mu.Lock()
	hang, entered := s.hangA, s.enteredA
	s.mu.Unlock()
	if hang != nil && strings.HasSuffix(name, "/a.go") {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-hang
	}
	return s.memStore.Replace(ctx, name, expect, h, content, o)
}

func newDropRig(t *testing.T) *dropRig {
	t.Helper()
	st := &dropStore{memStore: newMemStore(map[string]string{
		"/mem/ws/a.go": sample,
		"/mem/ws/b.go": "package b\n\nvar B = 1\n",
	}), enteredA: make(chan struct{}, 1)}
	d := &dropRig{st: st, outcomes: make(chan CloseOutcome, 8)}
	d.rig = newRig(t, Options{Root: "/mem/ws", Store: st, CloseWait: 300 * time.Millisecond,
		OnCloseOutcome: func(o CloseOutcome) { d.outcomes <- o }})
	d.open("b.go", Lines{From: 1, To: 1})
	d.sf.key(port.KeyUp, port.ModCmd)
	d.typeOK("// typed b\n")
	d.open("a.go", Lines{From: 1, To: 1})
	d.sf.key(port.KeyUp, port.ModCmd)
	d.typeOK("// typed a\n")
	d.state("two unsaved", func(s State) bool { return s.Unsaved == 2 })
	d.docs = map[string]*view.Document{}
	revh13OnWS(d.rig, func(ws *ui.Workspace) {
		for _, n := range []string{"a.go", "b.go"} {
			d.docs[n] = ws.DocumentOf(n)
		}
	})
	return d
}

func (d *dropRig) doc(name string) *view.Document { return d.docs[name] }

func (d *dropRig) text(name string) string { return d.doc(name).Buf.Snapshot().Text().String() }

// askAndDiscard opens the close prompt by RequestClose and answers it
// Discard all while input is under way (the gate entered): the close's
// decision waits for leave. It reports the prompt's state right after the
// answer.
func (d *dropRig) askAndDiscard(t *testing.T) (open bool, leave func()) {
	t.Helper()
	d.ed.RequestClose()
	if !revh13WaitModal(t, d.rig, true) {
		t.Fatal("premise: the close prompt did not open")
	}
	if !d.ed.cl.enter() {
		t.Fatal("premise: the gate refused the input")
	}
	var once sync.Once
	leave = func() { once.Do(d.ed.cl.leave) }
	t.Cleanup(leave)
	revh13OnWS(d.rig, func(ws *ui.Workspace) {
		ws.TestAnswerCloseModal(ui.ChooseDiscardAll)
		open = ws.CloseModalOpen()
	})
	return open, leave
}

func (d *dropRig) end(t *testing.T) {
	t.Helper()
	revh13OnWS(d.rig, func(ws *ui.Workspace) {
		if ws.CloseModalOpen() {
			ws.TestAnswerCloseModal(ui.ChooseCancel)
		}
	})
	d.ed.CloseDiscard()
	<-d.ed.Done()
}

func dropHuman(t *testing.T, doc *view.Document, actor buffer.ActorID, text string) {
	t.Helper()
	snap := doc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: actor, Base: snap.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
}

// promptBack checks the promise when the check fails after the answer:
// the prompt returns (no outcome said meanwhile), every named file holds
// its text and is unsaved, and nothing was reloaded.
func (d *dropRig) promptBack(t *testing.T, reloads map[string]uint64, words map[string][]string) {
	t.Helper()
	if !revh13WaitModal(t, d.rig, true) {
		t.Fatal("the prompt did not return after the check failed")
	}
	select {
	case o := <-d.outcomes:
		t.Fatalf("an outcome was said while the prompt is back: %+v", o)
	default:
	}
	for name, ws := range words {
		for _, w := range ws {
			if !strings.Contains(d.text(name), w) {
				t.Errorf("%s lost %q: %q", name, w, d.text(name))
			}
		}
		if got := d.doc(name).ReloadCount(); got != reloads[name] {
			t.Errorf("%s was reloaded (%d, was %d)", name, got, reloads[name])
		}
	}
	if u := d.ed.Unsaved(); !slices.Equal(u, []string{"a.go", "b.go"}) {
		t.Errorf("Unsaved = %v, want both files", u)
	}
}

func dropReloads(d *dropRig) map[string]uint64 {
	return map[string]uint64{"a.go": d.doc("a.go").ReloadCount(), "b.go": d.doc("b.go").ReloadCount()}
}

// Discard all ends the prompt in its own delivery and reads no file; the
// close goes through, and Unsaved after Done is empty (front's ruling).
func TestCloseDropEndsAtOnceReadsNothing(t *testing.T) {
	d := newDropRig(t)
	reads := d.st.reads.Load()
	reloads := dropReloads(d)
	open, leave := d.askAndDiscard(t)
	if open {
		t.Fatal("Discard all left the prompt open")
	}
	if n := d.st.reads.Load(); n != reads {
		t.Errorf("Discard all read the disk (%d reads)", n-reads)
	}
	leave()
	select {
	case o := <-d.outcomes:
		if o.Kind != ClosedDiscarded {
			t.Fatalf("outcome %+v, want ClosedDiscarded", o)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no outcome")
	}
	<-d.ed.Done()
	if n := d.st.reads.Load(); n != reads {
		t.Errorf("the close read the disk (%d reads)", n-reads)
	}
	for name, n := range reloads {
		if got := d.doc(name).ReloadCount(); got != n {
			t.Errorf("%s reloaded after the shut", name)
		}
	}
	if u := d.ed.Unsaved(); len(u) != 0 {
		t.Errorf("Unsaved after a modal Discard all = %v, want none", u)
	}
}

// Attack 2 (restated): typing after the answer, before the close's look:
// the prompt returns at once (not after inputWait), the text typed kept.
func TestCloseDropTypingAfterAnswerPromptReturns(t *testing.T) {
	d := newDropRig(t)
	defer d.end(t)
	reloads := dropReloads(d)
	if open, leave := d.askAndDiscard(t); open {
		t.Fatal("Discard all left the prompt open")
	} else {
		d.typeOK("// after\n") // the person's next key, into a.go
		start := time.Now()
		leave()
		d.promptBack(t, reloads, map[string][]string{"a.go": {"// typed a", "// after"}, "b.go": {"// typed b"}})
		if s := time.Since(start); s > time.Second {
			t.Errorf("the prompt took %v to return", s)
		}
	}
}

// Attack 5: an agent's edit lands on a named file after the answer: the
// prompt returns, nothing dropped.
func TestCloseDropAgentEditAfterAnswerPromptReturns(t *testing.T) {
	d := newDropRig(t)
	defer d.end(t)
	reloads := dropReloads(d)
	_, leave := d.askAndDiscard(t)
	dropHuman(t, d.doc("b.go"), view.Agent, "// agent\n")
	leave()
	d.promptBack(t, reloads, map[string][]string{"a.go": {"// typed a"}, "b.go": {"// typed b", "// agent"}})
}

// Attack 5: a multi-file apply holds the gate past inputWait after the
// answer: the prompt returns (waiting on it), nothing dropped.
func TestCloseDropHoldAfterAnswerPromptReturns(t *testing.T) {
	old := inputWait.Load()
	inputWait.Store(int64(150 * time.Millisecond))
	defer inputWait.Store(old)
	d := newDropRig(t)
	defer d.end(t)
	reloads := dropReloads(d)
	_, leave := d.askAndDiscard(t)
	release, ok := d.ed.cl.gate.g.Hold("renaming Foo to Bar")
	if !ok {
		t.Fatal("premise: hold refused")
	}
	defer release()
	leave()
	d.promptBack(t, reloads, map[string][]string{"a.go": {"// typed a"}, "b.go": {"// typed b"}})
	release()
	for range 5 {
		revh13OnWS(d.rig, func(*ui.Workspace) {})
	}
	if !revh13WaitModal(t, d.rig, true) {
		t.Fatal("the prompt ended by itself over unsaved files once the apply ended")
	}
}

// Attack 2 (restated): input stuck after the answer: CloseRefused within
// inputWait, the text kept.
func TestCloseDropStuckInputRefusedWithinInputWait(t *testing.T) {
	old := inputWait.Load()
	inputWait.Store(int64(200 * time.Millisecond))
	defer inputWait.Store(old)
	d := newDropRig(t)
	defer d.end(t)
	_, leave := d.askAndDiscard(t)
	defer leave()
	start := time.Now()
	select {
	case o := <-d.outcomes:
		if o.Kind != CloseRefused || !strings.Contains(o.Why, ErrInputStuck.Error()) {
			t.Fatalf("outcome %+v, want CloseRefused (input stuck)", o)
		}
		if s := time.Since(start); s > time.Second {
			t.Errorf("refused after %v, inputWait is 200ms", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no outcome while input was stuck")
	}
	if !strings.Contains(d.text("a.go"), "// typed a") || !strings.Contains(d.text("b.go"), "// typed b") {
		t.Errorf("a refused close dropped text")
	}
}

// Attack 6 (B): a save queued behind a save under way at the answer never
// enters the store, even when the close does not happen and the hung save
// ends later.
func TestCloseDropQueuedSaveNeverStarts(t *testing.T) {
	d := newDropRig(t)
	defer d.end(t)
	hang := make(chan struct{})
	var once sync.Once
	free := func() { once.Do(func() { close(hang) }) }
	defer free()
	d.st.mu.Lock()
	d.st.hangA = hang
	d.st.mu.Unlock()
	d.sf.spec("cmd-S")
	select {
	case <-d.st.enteredA:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: a.go's save never reached the store")
	}
	d.typeOK("// queued\n")
	d.sf.spec("cmd-S") // asked behind the hung save
	if cs := d.doc("a.go").CloseState(); !cs.Writing {
		t.Fatalf("premise: no save asked behind the hung one: %+v", cs)
	}
	replaces := d.st.replaces.Load()
	_, leave := d.askAndDiscard(t)
	dropHuman(t, d.doc("b.go"), view.Agent, "// agent\n") // the check fails: nothing closes
	leave()
	if !revh13WaitModal(t, d.rig, true) {
		t.Fatal("the prompt did not return")
	}
	revh13OnWS(d.rig, func(ws *ui.Workspace) { ws.TestAnswerCloseModal(ui.ChooseCancel) })
	d.st.mu.Lock()
	d.st.hangA = nil
	d.st.mu.Unlock()
	free()
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		revh13OnWS(d.rig, func(*ui.Workspace) {})
		time.Sleep(10 * time.Millisecond)
	}
	if n := d.st.replaces.Load(); n != replaces {
		t.Errorf("a save stopped by Discard all entered the store afterwards (%d writes)", n-replaces)
	}
	if !strings.Contains(d.text("a.go"), "// queued") {
		t.Errorf("a.go lost its text: %q", d.text("a.go"))
	}
	if u := d.ed.Unsaved(); !slices.Contains(u, "a.go") {
		t.Errorf("a.go is not unsaved after its saves were stopped: %v", u)
	}
}

// Attack 7: a dropped file's flight hangs (a reload whose read never
// answers): the close goes through, no reload starts after the shut, and
// Done comes within CloseWait.
func TestCloseDropOverHungFlightDoneWithinCloseWait(t *testing.T) {
	d := newDropRig(t)
	gate := make(chan struct{})
	defer close(gate)
	d.st.mu.Lock()
	d.st.readGate = gate
	d.st.mu.Unlock()
	if !d.doc("a.go").Reload() {
		t.Fatal("premise: a.go's reload did not start")
	}
	reloads := dropReloads(d)
	open, leave := d.askAndDiscard(t)
	if open {
		t.Fatal("Discard all left the prompt open")
	}
	leave()
	start := time.Now()
	select {
	case o := <-d.outcomes:
		if o.Kind != ClosedDiscarded {
			t.Fatalf("outcome %+v, want ClosedDiscarded", o)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no outcome")
	}
	select {
	case <-d.ed.Done():
	case <-time.After(time.Second):
		t.Fatalf("Done not within CloseWait (300ms) over a.go's hung reload: %v", time.Since(start))
	}
	for name, n := range reloads {
		if got := d.doc(name).ReloadCount(); got != n {
			t.Errorf("%s: a reload started after the shut", name)
		}
	}
}
