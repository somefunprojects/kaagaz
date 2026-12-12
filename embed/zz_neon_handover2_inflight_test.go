package embed

// Copied unchanged from 88dd2eaf (embed/zz_neon_handover2_test.go),
// the one function kept for this scenario.

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

func TestZZNeonHandover2InFlightJobMutatesBufferDuringCloseDecision(t *testing.T) {
	st := newMemStore(map[string]string{"/mem/ws/a.go": sample})
	r := newRig(t, Options{
		Root:      "/mem/ws",
		Store:     st,
		CloseWait: 500 * time.Millisecond,
	})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// edited\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	if err := r.ed.Run(ui.CmdSave); err != nil {
		t.Fatalf("CmdSave: %v", err)
	}
	r.state("clean after save", func(s State) bool { return !s.Dirty })

	// Simulate an in-flight cl.do job inside client.Frame -> c.run(h) that
	// mutates the buffer (e.g. a host command/edit on the UI goroutine).
	inJob := make(chan struct{})
	releaseJob := make(chan struct{})
	r.ed.cl.do(func(h port.Host, ws *ui.Workspace) {
		close(inJob)
		<-releaseJob
		ws.Event(h, port.PasteEvent{Text: "// pasted\n"})
	})
	select {
	case <-inJob:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for job to start")
	}

	closeDone := make(chan error, 1)
	go func() { closeDone <- r.ed.Close() }()

	// Give Close a moment; if it does not wait for the in-flight job, it returns nil right away.
	select {
	case err := <-closeDone:
		close(releaseJob)
		<-r.ed.Done()
		if err == nil {
			t.Fatalf("BIG R95/R98: Close() decided and returned nil while an in-flight cl.do job was running and mutated the buffer")
		}
	case <-time.After(150 * time.Millisecond):
		// Good: Close waited for the in-flight job. Release it so the edit makes the buffer dirty.
		close(releaseJob)
		select {
		case err := <-closeDone:
			if err == nil {
				t.Fatalf("BIG R95/R98: Close() returned nil even though in-flight job made a.go dirty")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for Close")
		}
	}
}
