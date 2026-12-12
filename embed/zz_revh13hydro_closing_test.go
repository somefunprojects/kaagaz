package embed

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// Promise 4: RequestClose on a clean editor while an input event is being
// processed must close cleanly, never open an empty close modal.
func TestZZRevH13HydroRequestCloseDuringInputOpensEmptyModal(t *testing.T) {
	root := t.TempDir()
	baseWrite(t, root, "a.go", sample)

	outcomes := make(chan CloseOutcome, 4)
	r := newRig(t, Options{
		Root: root,
		OnCloseOutcome: func(o CloseOutcome) {
			outcomes <- o
		},
	})
	r.open("a.go", Lines{From: 1, To: 1})
	r.settle()

	// Simulate an active input call (Event / ReplaceText) holding the input gate.
	if !r.ed.cl.enter() {
		t.Fatal("premise: cl.enter() failed")
	}
	r.ed.RequestClose()
	r.ed.cl.leave()
	r.settle()

	var modalOpen bool
	r.onWS(func(ws *ui.Workspace, _ port.Host) {
		modalOpen = ws.CloseModalOpen()
	})
	if modalOpen {
		t.Fatalf("RequestClose during input on clean editor opened an empty close modal")
	}
	select {
	case o := <-outcomes:
		if o.Kind != Closed {
			t.Fatalf("RequestClose outcome = %+v, want Closed", o)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("RequestClose never delivered Closed outcome")
	}
}

// Promise 4: RequestSleep on a clean editor while an input event is being
// processed should retry briefly (like the post-modal path) rather than
// immediately refusing with CloseRefused.
func TestZZRevH13HydroRequestSleepDuringInputRefusesInsteadOfRetrying(t *testing.T) {
	root := t.TempDir()
	state := t.TempDir()
	baseWrite(t, root, "a.go", sample)

	outcomes := make(chan CloseOutcome, 4)
	r := newRig(t, Options{
		Root:     root,
		StateDir: state,
		OnCloseOutcome: func(o CloseOutcome) {
			outcomes <- o
		},
	})
	r.open("a.go", Lines{From: 1, To: 1})
	r.settle()

	if !r.ed.cl.enter() {
		t.Fatal("premise: cl.enter() failed")
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		r.ed.cl.leave()
	}()
	r.ed.RequestSleep()

	select {
	case o := <-outcomes:
		if o.Kind != Closed {
			t.Fatalf("RequestSleep during brief input = %+v, want Closed", o)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("RequestSleep never delivered outcome")
	}
}
