package embed

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// BIG: When a dirty editor has an open RequestClose() modal for a.go and another
// open file b.go is deleted on disk (DiskConflict) while the modal is open,
// choosing Save all closes the modal and fires CloseRefused instead of keeping
// the modal open with CloseSaveFailed naming b.go.
func TestZZRev2H13RequestCloseOtherFileDeletedWhileModalOpenKeepsModalOpen(t *testing.T) {
	st := newMemStore(map[string]string{
		"/mem/ws/a.go": sample,
		"/mem/ws/b.go": sample,
	})
	outcomes := make(chan CloseOutcome, 4)
	r := newRig(t, Options{
		Root:           "/mem/ws",
		Store:          st,
		CloseWait:      time.Second,
		OnCloseOutcome: func(o CloseOutcome) { outcomes <- o },
	})
	r.open("b.go", Lines{From: 1, To: 1})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// dirty a\n")
	r.state("dirty", func(s State) bool { return s.Dirty })

	r.ed.RequestClose()
	if !revh13WaitModal(t, r, true) {
		r.ed.CloseDiscard()
		<-r.ed.Done()
		t.Fatal("premise: close modal never opened")
	}

	// While modal is open, b.go is deleted on disk -> DiskConflict.
	st.revh10Remove("/mem/ws/b.go")
	revh13OnWS(r, func(ws *ui.Workspace) {
		ws.DocumentOf("b.go").CheckDisk()
	})
	revh13OnWS(r, func(ws *ui.Workspace) {
		ws.TestAnswerCloseModal(ui.ChooseSaveAll)
	})

	var got CloseOutcome
	select {
	case got = <-outcomes:
	case <-time.After(5 * time.Second):
		r.ed.CloseDiscard()
		<-r.ed.Done()
		t.Fatal("timed out waiting for OnCloseOutcome")
	}

	var modalOpen bool
	revh13OnWS(r, func(ws *ui.Workspace) {
		modalOpen = ws.CloseModalOpen()
	})
	r.ed.CloseDiscard()
	<-r.ed.Done()

	if got.Kind == CloseRefused && !modalOpen {
		t.Fatalf("b.go deleted while modal open caused modal to close and RequestClose to report CloseRefused (%+v) instead of keeping modal open with CloseSaveFailed", got)
	}
}

// BIG: Calling CloseDiscard() while a RequestClose() modal is open never
// delivers OnCloseOutcome for the pending RequestClose(), hanging any host
// waiting for the request's outcome.
func TestZZRev2H13CloseDiscardWhileRequestCloseModalOpenDeliversOutcome(t *testing.T) {
	st := newMemStore(map[string]string{
		"/mem/ws/a.go": sample,
	})
	outcomes := make(chan CloseOutcome, 4)
	r := newRig(t, Options{
		Root:           "/mem/ws",
		Store:          st,
		CloseWait:      500 * time.Millisecond,
		OnCloseOutcome: func(o CloseOutcome) { outcomes <- o },
	})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// dirty\n")
	r.state("dirty", func(s State) bool { return s.Dirty })

	r.ed.RequestClose()
	if !revh13WaitModal(t, r, true) {
		r.ed.CloseDiscard()
		<-r.ed.Done()
		t.Fatal("premise: close modal never opened")
	}

	r.ed.CloseDiscard()
	<-r.ed.Done()

	select {
	case <-outcomes:
	case <-time.After(1 * time.Second):
		t.Fatal("OnCloseOutcome was never delivered after CloseDiscard() closed an editor with an open RequestClose() modal")
	}
}

// BIG: When RequestClose() and RequestSleep() join the same close modal on an
// editor with a memory-only Book (no StateDir), and a memory-only draft arrives
// before the modal is answered with Save all, RequestClose's decideAs(false,true)
// closes the editor (setting modalDone=true, asleep=false, losing the draft)
// and RequestSleep's decideAs(true,true) sees closed && fromModal && modalDone
// and returns nil -> reporting ClosedSaved for RequestSleep even though the
// editor is NOT asleep and lost a memory-only draft.
func TestZZRev2H13JoinedRequestCloseAndSleepWithMemoryDraftDoesNotReportSleepSaved(t *testing.T) {
	for trial := range 20 {
		st := newMemStore(map[string]string{
			"/mem/ws/a.go": sample,
		})
		outcomes := make(chan CloseOutcome, 4)
		r := newRig(t, Options{
			Root:           "/mem/ws",
			Store:          st,
			CloseWait:      500 * time.Millisecond,
			OnCloseOutcome: func(o CloseOutcome) { outcomes <- o },
		})
		r.open("a.go", Lines{From: 1, To: 1})
		r.sf.key(port.KeyUp, port.ModCmd)
		r.typeOK("// dirty\n")
		r.state("dirty", func(s State) bool { return s.Dirty })

		// Both join the modal while there are no drafts yet.
		r.ed.RequestClose()
		r.ed.RequestSleep()
		if !revh13WaitModal(t, r, true) {
			r.ed.CloseDiscard()
			<-r.ed.Done()
			t.Fatalf("trial %d: close modal never opened", trial)
		}

		// A memory-only draft arrives while the modal is open: Sleep cannot succeed.
		revh13OnWS(r, func(ws *ui.Workspace) {
			snap := ws.DocumentOf("a.go").Buf.Snapshot()
			if _, err := r.ed.book.Add("a.go", comments.Selection{Rev: uint64(snap.Rev()), Start: 0, End: 1, Quote: snap.Text().Slice(0, 1).String()}, "memory-only draft", comments.Human); err != nil {
				t.Fatal(err)
			}
			ws.BookChanged()
		})
		r.state("draft", func(s State) bool { return s.Drafts > 0 })

		revh13OnWS(r, func(ws *ui.Workspace) {
			ws.TestAnswerCloseModal(ui.ChooseSaveAll)
		})

		got := make([]CloseOutcome, 0, 2)
		deadline := time.After(5 * time.Second)
		for len(got) < 2 {
			select {
			case o := <-outcomes:
				got = append(got, o)
			case <-deadline:
				r.ed.CloseDiscard()
				<-r.ed.Done()
				t.Fatalf("trial %d: timed out waiting for 2 outcomes, got %+v", trial, got)
			}
		}
		<-r.ed.Done()

		savedCount := 0
		for _, o := range got {
			if o.Kind == ClosedSaved {
				savedCount++
			}
		}
		if savedCount == 2 {
			t.Fatalf("trial %d: joined RequestSleep reported ClosedSaved despite memory-only draft (asleep=%v, outcomes=%+v)", trial, r.ed.asleep, got)
		}
	}
}
