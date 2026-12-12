package front

// Round-3 review (sent-resend): recheck runs on the question's own
// goroutine, deferred in queryNow, after gopls has answered and before the
// answer is handed back. Its re-hash (onDisk: a whole-file read) and its
// load sweep (an Lstat of every file of the load's table) take no context:
// a read that does not return holds the answer, the folder's in-flight
// count and the caller past the question's deadline, for ever. The walk
// reads under a budget that gives up (gitobj.GuardValue); recheck does not.
//
// A stalled mount is the real case; a FIFO stands in for it here: the walk
// read x.go as a regular file, it is replaced by a FIFO with no writer
// before the re-hash, and open(O_RDONLY) waits for a writer. The order is
// forced: the fake holds its answer until the swap is made.

import (
	"context"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestZZResendR3RecheckReadHoldsAnswerPastCtx(t *testing.T) {
	r := newSentRig(t)
	write(t, r.x(), srcW)
	snap := r.snap() // the walk reads x.go: srcW, a change, so a batch

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	r.fk.set("hold", "")
	done := make(chan error, 1)
	go func() { _, err := r.h.Definition(ctx, atCall(r.root), snap); done <- err }()
	r.until("textDocument/definition") // sent, the batch written; gopls holds its answer

	if err := os.Remove(r.x()); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(r.x(), 0o644); err != nil {
		t.Fatal(err)
	}
	r.fk.unset("hold") // answered well inside ctx; recheck's read of x.go now waits

	select {
	case <-done:
		return
	case <-time.After(5 * time.Second):
		t.Errorf("Definition answered by gopls inside its 1 s ctx has not returned 4 s after the deadline: " +
			"recheck's re-hash (onDisk, diskguard.ReadFile) blocks on x.go and takes no ctx; " +
			"want the question back by its deadline (recheck bounded, or off the answer's path)")
	}
	// Let the read go (a writer opens and closes: EOF), so the rig can shut down.
	if w, err := os.OpenFile(r.x(), os.O_WRONLY, 0); err == nil {
		_ = w.Close()
	}
	<-done
}
