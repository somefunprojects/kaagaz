package embed

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func cd1AgentEdit(t *testing.T, doc *view.Document, text string) {
	t.Helper()
	snap := doc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
}

type cd1GateStore struct {
	*memStore
	mu       sync.Mutex
	readGate map[string]chan struct{}
	inRead   map[string]chan struct{}
	hangSave map[string]chan struct{}
	inSave   map[string]chan struct{}
}

func newCD1GateStore(files map[string]string) *cd1GateStore {
	return &cd1GateStore{
		memStore: newMemStore(files),
		readGate: map[string]chan struct{}{},
		inRead:   map[string]chan struct{}{},
		hangSave: map[string]chan struct{}{},
		inSave:   map[string]chan struct{}{},
	}
}

func (s *cd1GateStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	s.mu.Lock()
	var gate, entered chan struct{}
	for suf, ch := range s.readGate {
		if strings.HasSuffix(name, "/"+suf) {
			gate = ch
			entered = s.inRead[suf]
			break
		}
	}
	s.mu.Unlock()
	if entered != nil {
		select {
		case entered <- struct{}{}:
		default:
		}
	}
	if gate != nil {
		<-gate
	}
	return s.memStore.Read(ctx, name)
}

func (s *cd1GateStore) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error) {
	s.mu.Lock()
	var hang, entered chan struct{}
	for suf, ch := range s.hangSave {
		if strings.HasSuffix(name, "/"+suf) {
			hang = ch
			entered = s.inSave[suf]
			break
		}
	}
	s.mu.Unlock()
	if entered != nil {
		select {
		case entered <- struct{}{}:
		default:
		}
	}
	if hang != nil {
		<-hang
	}
	return s.memStore.Replace(ctx, name, expect, h, content, o)
}

// BIG (regression vs editor): embed/closing.go:269 checks len(e.unsavedNow())==0
// without excluding drops. After the person answers Discard all on unsaved a.go,
// a.go stays KeptUnsaved until the gate shuts; if clean b.go is briefly reading
// from disk (a reload or merge lasting 80ms, well within inputWait), decideWithin
// sees len(e.unsavedNow())==1, skips the bringing wait, returns ErrUnsaved: b.go
// immediately, and afterDecide reopens the close modal asking about a.go again.
func TestZZCloseDrop1DiscardAllReopensModalOverBriefCleanReload(t *testing.T) {
	st := newCD1GateStore(map[string]string{
		"/mem/ws/a.go": sample,
		"/mem/ws/b.go": "package b\n\nvar B = 1\n",
	})
	outcomes := make(chan CloseOutcome, 8)
	r := newRig(t, Options{
		Root:           "/mem/ws",
		Store:          st,
		CloseWait:      time.Second,
		OnCloseOutcome: func(o CloseOutcome) { outcomes <- o },
	})
	defer func() {
		r.ed.CloseDiscard()
		<-r.ed.Done()
	}()

	r.open("b.go", Lines{From: 1, To: 1})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// typed a\n")
	r.state("one unsaved", func(s State) bool { return s.Unsaved == 1 })

	var docB *view.Document
	revh13OnWS(r, func(ws *ui.Workspace) { docB = ws.DocumentOf("b.go") })
	if docB == nil {
		t.Fatal("premise: b.go document missing")
	}

	r.ed.RequestClose()
	if !revh13WaitModal(t, r, true) {
		t.Fatal("premise: close modal did not open")
	}
	if !r.ed.cl.enter() {
		t.Fatal("premise: gate refused enter")
	}
	var leaveOnce sync.Once
	leave := func() { leaveOnce.Do(r.ed.cl.leave) }
	defer leave()

	// Answer Discard all for a.go while gate is entered so decideAs waits.
	revh13OnWS(r, func(ws *ui.Workspace) {
		ws.TestAnswerCloseModal(ui.ChooseDiscardAll)
	})

	// Clean b.go starts a brief 80ms disk read (reload/merge) before decideAs checks.
	gateB := make(chan struct{})
	inReadB := make(chan struct{}, 2)
	var relB sync.Once
	releaseB := func() { relB.Do(func() { close(gateB) }) }
	defer releaseB()
	st.mu.Lock()
	st.readGate["b.go"] = gateB
	st.inRead["b.go"] = inReadB
	st.mu.Unlock()

	if !docB.Reload() {
		t.Fatal("premise: clean b.go Reload did not start")
	}
	select {
	case <-inReadB:
	case <-time.After(2 * time.Second):
		t.Fatal("premise: b.go reload never reached Store.Read")
	}

	// Let decideAs run while b.go is mid-read; release b.go's read 80ms later.
	go func() {
		time.Sleep(80 * time.Millisecond)
		st.mu.Lock()
		delete(st.readGate, "b.go")
		st.mu.Unlock()
		releaseB()
	}()
	leave()

	// Expected: decideAs waits 80ms for clean b.go's read and closes ClosedDiscarded.
	select {
	case o := <-outcomes:
		if o.Kind != ClosedDiscarded {
			t.Fatalf("got outcome %+v, want ClosedDiscarded", o)
		}
	case <-time.After(1 * time.Second):
		var open bool
		var text string
		revh13OnWS(r, func(ws *ui.Workspace) {
			open = ws.CloseModalOpen()
			text = ws.ModalText()
		})
		t.Fatalf("Discard all failed to close over clean b.go's 80ms read: modalOpen=%v modal=%q", open, text)
	}
}

// BIG: When a clean file a.go is deleted on disk (DiskConflict="deleted",
// s.Rev()==savedRev) and the person presses cmd-S to recreate it, its save
// hangs in Store.Replace (d.state=SaveSaving, FlightSave). On RequestClose ->
// Discard all, dropAll calls a.go.StopSaves(), which retires the save and sets
// d.state=SaveIdle, d.reason="". If the close check then fails (e.g. b.go gets
// an edit after the answer), a.go is STILL deleted on disk and its recreate
// save never landed, yet a.go.CloseState() is now completely clean
// ({KeptClean, FlightNone, DiskConflict: false}). a.go vanishes from the
// reopened modal and from Unsaved(), and saving b.go then lets Editor.Close()
// return nil and silently lose a.go.
func TestZZCloseDrop1StopSavesOnDeletedFileHidesUnsavedAfterFailedCheck(t *testing.T) {
	st := newCD1GateStore(map[string]string{
		"/mem/ws/a.go": sample,
		"/mem/ws/b.go": "package b\n\nvar B = 1\n",
	})
	outcomes := make(chan CloseOutcome, 8)
	r := newRig(t, Options{
		Root:           "/mem/ws",
		Store:          st,
		CloseWait:      time.Second,
		OnCloseOutcome: func(o CloseOutcome) { outcomes <- o },
	})
	defer func() {
		r.ed.CloseDiscard()
		<-r.ed.Done()
	}()

	r.open("b.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// typed b\n")
	r.open("a.go", Lines{From: 1, To: 1})
	r.state("one unsaved", func(s State) bool { return s.Unsaved == 1 })

	var docA, docB *view.Document
	revh13OnWS(r, func(ws *ui.Workspace) {
		docA = ws.DocumentOf("a.go")
		docB = ws.DocumentOf("b.go")
	})

	// Delete a.go on disk so it enters DiskConflict ("deleted").
	st.fableh10RemoveQuiet("/mem/ws/a.go")
	docA.CheckDisk()
	docA.WaitSave()
	if cs := docA.CloseState(); !cs.DiskConflict {
		t.Fatalf("premise: a.go not DiskConflict after delete: %+v", cs)
	}

	// Person presses cmd-S to recreate a.go; the save hangs in Store.Replace.
	hangA := make(chan struct{})
	inSaveA := make(chan struct{}, 2)
	var relA sync.Once
	releaseA := func() { relA.Do(func() { close(hangA) }) }
	defer releaseA()
	st.mu.Lock()
	st.hangSave["a.go"] = hangA
	st.inSave["a.go"] = inSaveA
	st.mu.Unlock()

	if !docA.Save(false) {
		t.Fatal("premise: a.go recreate save did not start")
	}
	select {
	case <-inSaveA:
	case <-time.After(2 * time.Second):
		t.Fatal("premise: a.go save never entered Store.Replace")
	}
	if cs := docA.CloseState(); cs.Flight != view.FlightSave {
		t.Fatalf("premise: a.go not FlightSave: %+v", cs)
	}

	// RequestClose opens modal naming a.go (saving) and b.go (unsaved).
	r.ed.RequestClose()
	if !revh13WaitModal(t, r, true) {
		t.Fatal("premise: close modal did not open")
	}
	if !r.ed.cl.enter() {
		t.Fatal("premise: gate refused enter")
	}
	var leaveOnce sync.Once
	leave := func() { leaveOnce.Do(r.ed.cl.leave) }
	defer leave()

	revh13OnWS(r, func(ws *ui.Workspace) {
		ws.TestAnswerCloseModal(ui.ChooseDiscardAll)
	})
	// b.go gets an edit after the answer so the close check fails and the prompt returns.
	cd1AgentEdit(t, docB, "// agent\n")
	leave()

	if !revh13WaitModal(t, r, true) {
		t.Fatal("premise: prompt did not return after b.go changed")
	}
	// Cancel the returned prompt.
	revh13OnWS(r, func(ws *ui.Workspace) {
		ws.TestAnswerCloseModal(ui.ChooseCancel)
	})
	select {
	case o := <-outcomes:
		if o.Kind != CloseCancelled {
			t.Fatalf("premise: outcome = %+v, want CloseCancelled", o)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("premise: no Cancel outcome")
	}

	// a.go does NOT exist on disk and its recreate save was stopped; it must
	// NOT report clean (nor vanish from Unsaved/Close)!
	if _, id, _ := st.memStore.Read(context.Background(), "/mem/ws/a.go"); id.Exists {
		t.Fatal("premise: a.go unexpectedly exists on disk")
	}
	if cs := docA.CloseState(); !cs.Unsaved() && !cs.DiskConflict {
		t.Fatalf("a.go is deleted on disk and its recreate save was stopped by Discard all, yet CloseState is clean: %+v (Unsaved=%v)",
			cs, r.ed.Unsaved())
	}
	if u := r.ed.Unsaved(); !slices.Contains(u, "a.go") && !docA.CloseState().DiskConflict {
		t.Fatalf("a.go missing from Unsaved (%v) and DiskConflict=false", u)
	}
}
