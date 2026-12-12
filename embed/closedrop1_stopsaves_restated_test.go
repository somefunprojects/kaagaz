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
)

// TestZZCloseDrop1StopSavesOnDeletedFileHidesUnsavedAfterFailedCheck
// (zz_closedrop1_close_test.go, skipped by name) restated: its premise
// started the recreate with a clean tab's Save over a file deleted on disk,
// which R39 (1) as amended 2026-12-10 refuses (a tab with nothing of the
// person's never writes back). Here the person typed into a.go first, so
// the cmd-S is theirs; everything after is the original's, byte for byte.
// Promise: Discard all's StopSaves on a deleted file whose recreate is in
// flight does not hide, once the close check failed and the prompt was
// cancelled, that the text is unsaved.
func TestCloseDrop1StopSavesOnDeletedFileHidesUnsavedAfterFailedCheckRestated(t *testing.T) {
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
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// typed a\n") // the save below is the person's: a tab they typed into (R39 (1) as amended)
	r.state("two unsaved", func(s State) bool { return s.Unsaved == 2 })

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
