package front

// Round-3 review (sent-resend): an answer-first question checks the table
// twice, before its call and after (queryNow: "a feed, open or close
// since"); the second check applies the marks queued during the call. But
// a "no identifier found" answer returns before the second check
// (classify -> ErrNoIdent), so a mark queued while the question was at
// gopls never stops it: the host is told "no identifier" from bytes gopls
// holds that the table no longer vouches for.
//
// Forced order: the answer-first question passes its first check and
// reaches gopls (held); then a walk-first question's re-hash finds x.go
// differs from what was sent and queues its mark (recheck, called here
// at that point: the walk-first question's own deferred recheck runs on
// its goroutine when its answer arrives, which can be this window); then
// gopls answers "no identifier found".
//
// The class predates the piece (a feed during the call also skips the
// check on editor); the piece adds marks that the check was meant to see.

import (
	"context"
	"errors"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

func TestZZResendR3NoIdentAnswerSkipsMarkQueuedDuringCall(t *testing.T) {
	r := newSentRig(t)
	write(t, r.x(), srcW)
	snap := r.snap()
	r.def(snap) // walk-first: x.go sent as srcW, the disk still srcW: no mark
	r.until("textDocument/definition")

	var f *folder
	withLock(&r.h.fr.mu, func() { f = r.h.fr.folders[r.root] })
	cl := r.h.Gopls()

	r.fk.set("def.json", "ERR:no identifier found")
	r.fk.set("hold", "")
	done := make(chan error, 1)
	go func() {
		_, err := r.h.DefinitionAsIs(context.Background(), atCall(r.root), snap)
		done <- err
	}()
	r.until("textDocument/definition") // the first check passed; the question is at gopls

	write(t, r.x(), srcG) // what gopls read, not what was sent
	r.h.fr.recheck(f, cl, &batch{snap: snap, paths: []string{"x.go"}}, true)
	var queued int
	withLock(&f.pmu, func() { queued = len(f.marks) })
	if queued == 0 {
		t.Fatal("setup: recheck queued no mark for x.go")
	}
	r.fk.unset("hold")

	err := <-done
	var na *lookup.NotAsIs
	if !errors.As(err, &na) {
		t.Errorf("DefinitionAsIs with a mark for x.go queued during its call: err = %v; "+
			"want NotAsIs (the second check, which a located answer gets, applies the mark and refuses)", err)
	}
}
