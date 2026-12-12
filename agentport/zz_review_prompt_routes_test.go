package agentport_test

import (
	"context"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/textsink"
	"github.com/somefunprojects/kaagaz/comments"
)

// Class: a gate kept "in the sidecar" is read from the sidecar only at
// start. Two editor windows share one Book (one sidecar); each has its own
// Outbox and its own text sink over the one system clipboard. Window A
// copies batch one to the clipboard (HandedOver, not taken). Window B,
// already running, sends batch two to the same session: nothing in B's
// Outbox looks at the Book's untaken hand-over, so batch two overwrites the
// clipboard before the human pasted batch one, and batch one is reported
// "handed over" though it is no longer anywhere.
func TestZZReviewPromptTwoWindowsOverwriteUntakenHandOver(t *testing.T) {
	r := newRouteRig(t, nil)

	// Window B: same Book, same clipboard and terminals, its own sink and Outbox.
	textB := textsink.New(r.h, r.clip, "/w")
	outB := agentport.NewOutbox(textB, r.book, agentport.OutboxOptions{})
	t.Cleanup(outB.Close)

	b1 := r.seal(1)
	r.send(b1, viaClip)
	r.is(b1, comments.HandedOver)

	b2 := r.seal(1)
	if err := outB.Send(b2, viaClip); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := outB.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(r.clip.Texts()); n != 1 {
		t.Fatalf("batch two was copied over batch one, which no human said was taken (clipboard set %d times)", n)
	}
	if got, _ := r.book.Batch(b2.ID); got.Delivery == comments.HandedOver {
		t.Fatal("batch two handed over while batch one is not taken")
	}
}
