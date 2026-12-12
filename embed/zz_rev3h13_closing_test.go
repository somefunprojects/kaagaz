package embed

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// BIG: Calling CloseDiscard() after RequestClose() has queued OpenCloseModal
// via cl.do(...) but before the UI goroutine runs c.jobs drops c.jobs in
// cl.drop() while ws.modal is still nil, so OnCloseOutcome is never delivered
// and any host waiting for the RequestClose() outcome hangs forever.
func TestZZRev3H13CloseDiscardBeforeQueuedModalRunsDeliversOutcome(t *testing.T) {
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

	// RequestClose() returns ErrUnsaved from decide() and queues OpenCloseModal
	// via cl.do(...). Immediately calling CloseDiscard() before the frame runs
	// must still deliver OnCloseOutcome instead of dropping the queued job.
	r.ed.RequestClose()
	r.ed.CloseDiscard()
	<-r.ed.Done()

	select {
	case <-outcomes:
	case <-time.After(1 * time.Second):
		t.Fatal("OnCloseOutcome was never delivered when CloseDiscard() ran before queued OpenCloseModal executed")
	}
}
