package embed

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// P3 small 3 of notes/experiments/embed-read-review-2026-11-26.md, on
// editor 0f9ab732 (triage): CloseDiscard while RequestClose's
// modal is open closes the editor, but ui's Close ends the modal with
// OutcomeCancelled (ui/workspace.go: Close), which embed tells the host as
// CloseCancelled ("everything as it was"). The host then believes the
// editor is still open.
func TestZZEmbedReadCloseDiscardWithTheModalOpenIsNotToldCancelled(t *testing.T) {
	outcomes := make(chan CloseOutcome, 4)
	r := newRig(t, Options{Root: localRoot(t), OnCloseOutcome: func(o CloseOutcome) { outcomes <- o }})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// unsaved\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	r.ed.RequestClose()
	if !revh13WaitModal(t, r, true) {
		t.Fatal("premise: the close modal never opened")
	}
	r.ed.CloseDiscard()
	select {
	case <-r.ed.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("CloseDiscard did not finish")
	}
	select {
	case o := <-outcomes:
		if o.Kind == CloseCancelled {
			t.Errorf("the editor closed (CloseDiscard) but RequestClose was answered CloseCancelled: %+v", o)
		}
	case <-time.After(3 * time.Second):
		t.Error("RequestClose was never answered")
	}
}
