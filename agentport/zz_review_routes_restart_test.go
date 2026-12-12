package agentport_test

import (
	"testing"

	"github.com/somefunprojects/kaagaz/agentport/textsink"
	"github.com/somefunprojects/kaagaz/comments"
)

// Class: a hand-over survives restart / one at a time per text session.
// Batch one is typed into the terminal and nobody says it was taken; batch
// two waits for that. The editor restarts: the sink's "previous not yet
// taken" lived only in memory, so batch two is typed straight after batch
// one, which the human may not have read yet.
func TestZZReviewRoutesNotTakenSurvivesRestart(t *testing.T) {
	r := newRouteRig(t, nil)
	b1 := r.seal(1)
	r.send(b1, viaTerm)
	r.is(b1, comments.HandedOver)
	b2 := r.seal(1)
	r.send(b2, viaTerm)
	r.is(b2, comments.Held) // before the restart: waiting for "taken"

	r.out.Close()
	r.openBook()
	r.text = textsink.New(r.h, r.clip, "/w")
	r.port = r.text
	r.startOutbox()
	r.flush()
	r.out.Kick()
	r.flush()
	if n := len(r.h.Typed(term)); n != 1 {
		t.Fatalf("after a restart batch two was typed without the human saying batch one was taken (typed %d times)", n)
	}
	r.is(b2, comments.Held)
}
