package embed

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// closer4DoubtStore is cd1GateStore whose next write of a.go answers
// "outcome unknown" once (lose), writing nothing.
type closer4DoubtStore struct {
	*cd1GateStore
	lmu  sync.Mutex
	lose bool
}

func (s *closer4DoubtStore) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error) {
	s.lmu.Lock()
	lose := s.lose
	s.lose = false
	s.lmu.Unlock()
	if lose {
		return filestore.Result{}, filestore.ErrUnknownOutcome
	}
	return s.cd1GateStore.Replace(ctx, name, expect, h, content, o)
}

// TestZZCloseDrop1StopSavesOnDeletedFileHidesUnsavedAfterFailedCheck's
// promise, pinned without the person's unsaved text holding it up (the
// restatement in closedrop1_stopsaves_restated_test.go types into a.go,
// so a.go reads unsaved whether or not StopSaves marks the stopped save).
// Here a.go's text is the file's: the person typed, saved (outcome
// unknown: a save in doubt), and undid back to the file's text. The file
// is deleted on disk; the person's cmd-S writes it back (a save in doubt
// makes the text theirs, R39 as amended: oursLocked), and that save hangs.
// The quit's Discard all stops both saves (StopSaves retires the one in
// doubt too); an edit of b.go after the answer fails the check and the
// prompt comes back; the person cancels.
// Promise: a.go, deleted on disk, its write-back stopped, never reads
// clean afterwards: it is still unsaved (or asked about as deleted).
// Green on 1d7c8f9c9. Reviewer's note (round 4): this does not isolate
// StopSaves' "stopped" marker either. With the marker removed it stays
// green, because the save in doubt's failure (saveFailed) is never cleared
// while a save is in doubt, so a.go reads KeptUnsaved anyway. Every route
// found that still admits a cmd-S over a deleted file (typed text, or a
// save in doubt) keeps a second reason for "unsaved"; the marker is a
// second guard on each, not the only one.
func TestZZCloseR4StopSavesInDoubtDeletedFileNotCleanAfterFailedCheck(t *testing.T) {
	st := &closer4DoubtStore{cd1GateStore: newCD1GateStore(map[string]string{
		"/mem/ws/a.go": sample,
		"/mem/ws/b.go": "package b\n\nvar B = 1\n",
	})}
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
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// mine\n")
	st.lmu.Lock()
	st.lose = true
	st.lmu.Unlock()
	r.sf.chord('S', port.ModCmd) // outcome unknown: a save in doubt
	r.settle()
	r.sf.chord('Z', port.ModCmd) // back to the file's text
	r.settle()

	var docA, docB *view.Document
	revh13OnWS(r, func(ws *ui.Workspace) {
		docA = ws.DocumentOf("a.go")
		docB = ws.DocumentOf("b.go")
	})
	docA.WaitSave()
	if got := docA.Buf.Snapshot().Text().String(); got != sample {
		t.Fatalf("premise: a.go not back to the file's text: %q", got)
	}
	if cs := docA.CloseState(); cs.Kept != view.KeptInDoubt {
		t.Fatalf("premise: a.go's save not in doubt: %+v", cs)
	}

	st.fableh10RemoveQuiet("/mem/ws/a.go")
	docA.CheckDisk()
	docA.WaitSave()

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
		t.Fatalf("premise: a.go's write-back did not start: %+v", docA.CloseState())
	}
	select {
	case <-inSaveA:
	case <-time.After(2 * time.Second):
		t.Fatal("premise: a.go's save never reached the store")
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
	revh13OnWS(r, func(ws *ui.Workspace) { ws.TestAnswerCloseModal(ui.ChooseDiscardAll) })
	cd1AgentEdit(t, docB, "// agent\n") // the check fails: the prompt comes back
	leave()
	if !revh13WaitModal(t, r, true) {
		t.Fatal("premise: prompt did not return after b.go changed")
	}
	revh13OnWS(r, func(ws *ui.Workspace) { ws.TestAnswerCloseModal(ui.ChooseCancel) })
	select {
	case o := <-outcomes:
		if o.Kind != CloseCancelled {
			t.Fatalf("premise: outcome %+v, want CloseCancelled", o)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("premise: no Cancel outcome")
	}

	if _, id, _ := st.memStore.Read(context.Background(), "/mem/ws/a.go"); id.Exists {
		t.Fatal("premise: a.go exists on disk")
	}
	cs := docA.CloseState()
	if !cs.Unsaved() && !cs.DiskConflict {
		t.Fatalf("a.go is deleted on disk and its write-back was stopped, yet it reads clean: %+v", cs)
	}
	if u := r.ed.Unsaved(); !slices.Contains(u, "a.go") && !cs.DiskConflict {
		t.Fatalf("a.go missing from Unsaved (%v) and not asked about as deleted", u)
	}
}
