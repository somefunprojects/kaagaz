package comments

import (
	"errors"
	"testing"
)

// HandedOver (R26): the end of a route that cannot confirm arrival. Only
// Sending reaches it; it is final; its comments stay Sent; it takes no
// outcome; a replay keeps it.
func TestHandedOverIsFinalAndKeepsCommentsSent(t *testing.T) {
	for _, from := range []DeliveryState{Sealed, Held, Queued, Delivered, Uncertain} {
		b, _, _ := three(t)
		bt := must(b.Seal(SealOptions{}))(t)
		paths := map[DeliveryState][]DeliveryState{Sealed: {}, Held: {Held}, Queued: {Held, Sending, Queued},
			Delivered: {Held, Sending, Delivered}, Uncertain: {Held, Sending, Uncertain}}
		deliver(t, b, bt.ID, paths[from]...)
		if err := b.SetDelivery(bt.ID, DeliveryUpdate{State: HandedOver}); !errors.Is(err, ErrTransition) {
			t.Fatalf("%s -> handed-over: %v", from, err)
		}
	}
	b, _, ids := three(t)
	bt := must(b.Seal(SealOptions{}))(t)
	deliver(t, b, bt.ID, Held, Sending, HandedOver)
	if !HandedOver.Final() {
		t.Fatal("not final")
	}
	if err := b.SetDelivery(bt.ID, DeliveryUpdate{State: Held}); !errors.Is(err, ErrBatchClosed) {
		t.Fatalf("out of handed-over: %v", err)
	}
	if err := b.RetryDelivery(bt.ID); !errors.Is(err, ErrTransition) {
		t.Fatalf("retry: %v", err)
	}
	if s := state(b, ids[0]); s != Sent {
		t.Fatalf("comment is %s", s)
	}
	if err := b.ReportOutcome(bt.ID, ids[0], Edited, ""); !errors.Is(err, ErrStale) {
		t.Fatalf("outcome on a handed-over batch: %v", err)
	}
	checkReplay(t, b)
}
