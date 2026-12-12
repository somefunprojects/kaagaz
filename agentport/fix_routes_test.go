package agentport_test

import (
	"errors"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport/textsink"
	"github.com/somefunprojects/kaagaz/comments"
)

func (r *routeRig) restart() {
	r.t.Helper()
	r.out.Close()
	r.openBook()
	r.text = textsink.New(r.h, r.clip, "/w")
	r.port = r.text
	r.startOutbox()
	r.flush()
}

// The hold kept across a restart is released by the human's word to the new
// sink (an unkeyed EvTaken), and that word is recorded, so a second restart
// does not hold the session for the same batch again.
func TestTakenAfterRestartIsRecorded(t *testing.T) {
	r := newRouteRig(t, nil)
	b1 := r.seal(1)
	r.send(b1, viaTerm)
	b2 := r.seal(1)
	r.send(b2, viaTerm)
	r.is(b2, comments.Held)

	r.restart()
	r.is(b2, comments.Held)
	r.text.Taken(term)
	r.flush()
	r.is(b2, comments.HandedOver)
	if got, _ := r.book.Batch(b1.ID); !got.Taken {
		t.Fatal("the human's word that batch one was taken was not recorded")
	}

	// Batch two is not said taken: after another restart batch three waits
	// for it, and only for it.
	r.restart()
	if got, _ := r.book.Batch(b1.ID); !got.Taken {
		t.Fatal("taken lost on replay")
	}
	b3 := r.seal(1)
	r.send(b3, viaTerm)
	r.is(b3, comments.Held)
	r.text.Taken(term)
	r.flush()
	r.is(b3, comments.HandedOver)
	if n := len(r.h.Typed(term)); n != 3 {
		t.Fatalf("typed %d", n)
	}
}

// Taken is a fact about a hand-over only.
func TestTakenOnlyForHandedOver(t *testing.T) {
	r := newRouteRig(t, nil)
	b := r.seal(1)
	if err := r.book.SetDelivery(b.ID, comments.DeliveryUpdate{State: comments.HandedOver, Taken: true}); !errors.Is(err, comments.ErrTransition) {
		t.Fatalf("taken on a sealed batch: %v", err)
	}
	r.send(b, viaClip)
	r.is(b, comments.HandedOver)
	r.text.Taken(textsink.ClipboardSession)
	r.flush()
	if got, _ := r.book.Batch(b.ID); !got.Taken {
		t.Fatal("not recorded")
	}
	if err := r.book.SetDelivery(b.ID, comments.DeliveryUpdate{State: comments.HandedOver, Taken: true}); err != nil {
		t.Fatalf("saying it again: %v", err)
	}
	if err := r.book.SetDelivery(b.ID, comments.DeliveryUpdate{State: comments.HandedOver}); !errors.Is(err, comments.ErrBatchClosed) {
		t.Fatalf("other change of a handed-over batch: %v", err)
	}
}
