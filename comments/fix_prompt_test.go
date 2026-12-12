package comments

import (
	"errors"
	"testing"
)

// The gates that block sending are read from the Book at the claim: a batch
// bound to a session whose earlier hand-over is not said taken, or whose
// other batch is being sent or uncertain, cannot be claimed (ErrGated), by
// any window; the gate opens when the Book records the change.
func TestSendGateIsReadAtTheClaim(t *testing.T) {
	b, _, ids := three(t)
	ok(t, b.SetExcluded(ids[1], true))
	ok(t, b.SetExcluded(ids[2], true))
	b1 := must(b.Seal(SealOptions{}))(t)
	ok(t, b.SetExcluded(ids[1], false))
	b2 := must(b.Seal(SealOptions{}))(t)
	ok(t, b.SetDelivery(b1.ID, DeliveryUpdate{State: Held, Target: "text:clipboard"}))
	ok(t, b.SetDelivery(b2.ID, DeliveryUpdate{State: Held, Target: "text:clipboard"}))
	ok(t, b.SetDelivery(b1.ID, DeliveryUpdate{State: Sending}))
	if err := b.SetDelivery(b2.ID, DeliveryUpdate{State: Sending}); !errors.Is(err, ErrGated) {
		t.Fatalf("claim while another batch is sending: %v", err)
	}
	ok(t, b.SetDelivery(b1.ID, DeliveryUpdate{State: HandedOver}))
	var ge *GateError
	if err := b.SendGate(b2.ID); !errors.As(err, &ge) || !ge.Untaken || ge.Blocker != b1.ID {
		t.Fatalf("gate after the hand-over: %v", err)
	}
	if err := b.SetDelivery(b2.ID, DeliveryUpdate{State: Sending}); !errors.Is(err, ErrGated) {
		t.Fatalf("claim while a hand-over is not taken: %v", err)
	}
	ok(t, b.SetDelivery(b1.ID, DeliveryUpdate{State: HandedOver, Taken: true}))
	ok(t, b.SendGate(b2.ID))
	ok(t, b.SetDelivery(b2.ID, DeliveryUpdate{State: Sending}))
	ok(t, b.SetDelivery(b2.ID, DeliveryUpdate{State: Uncertain}))
	checkReplay(t, b)
}
