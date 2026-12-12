package gitobj

import (
	"errors"
	"testing"
	"time"
)

// R100 (rev3): restart. A read under way when git object reads died, whose
// result lands after a new editor started them fresh (Revive), is a late
// result of the dead service: it is dropped (ErrDead), as one landing
// before the Revive is. The service a new editor starts must not hand
// back the dead one's answers.
func TestRev3R100ReadFromBeforeTheDeathLandingAfterReviveIsDropped(t *testing.T) {
	t.Cleanup(Revive)
	release := make(chan struct{})
	slow := make(chan error, 1)
	go func() {
		_, err := GuardValue(nil, func() (int, error) { <-release; return 42, nil })
		slow <- err
	}()
	time.Sleep(20 * time.Millisecond) // the slow read is under way

	if _, err := GuardValue(nil, func() (int, error) { panic("rev3: object reader bug") }); !errors.Is(err, ErrDead) {
		t.Fatalf("the panicking read: %v, want ErrDead", err)
	}
	Revive() // a new editor starts git object reads fresh
	close(release)
	select {
	case err := <-slow:
		if err == nil {
			t.Fatal("a read from before the death, landing after the restart, was handed back as the new service's result")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the read under way never returned")
	}
}
