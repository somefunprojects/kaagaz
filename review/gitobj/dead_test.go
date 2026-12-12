package gitobj

import (
	"errors"
	"testing"
	"time"
)

// R100 (front's ruling): a panic in a guarded read marks git object reads
// dead for the process: that call returns ErrDead (no re-raise into the
// caller), a read already under way that lands after the death has its
// result dropped (ErrDead), later reads do not run, and Revive starts them
// again.
func TestPanicMarksReadsDeadAndDropsLateResults(t *testing.T) {
	t.Cleanup(Revive)
	release := make(chan struct{})
	slow := make(chan error, 1)
	go func() {
		v, err := GuardValue(nil, func() (int, error) { <-release; return 42, nil })
		if err == nil {
			err = errors.New("the late result was handed back")
			_ = v
		}
		slow <- err
	}()
	time.Sleep(20 * time.Millisecond) // the slow read is under way

	_, err := GuardValue(nil, func() (int, error) { panic("object reader bug") })
	if !errors.Is(err, ErrDead) {
		t.Fatalf("the panicking read: %v, want ErrDead", err)
	}
	close(release)
	select {
	case err := <-slow:
		if !errors.Is(err, ErrDead) {
			t.Fatalf("a read that landed after the death: %v, want ErrDead (its result dropped)", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the read under way never returned")
	}
	if _, err := GuardValue(nil, func() (int, error) { t.Error("ran while dead"); return 0, nil }); !errors.Is(err, ErrDead) {
		t.Fatalf("a later read: %v, want ErrDead", err)
	}
	Revive()
	if v, err := GuardValue(nil, func() (int, error) { return 7, nil }); err != nil || v != 7 {
		t.Fatalf("after Revive: %v, %v", v, err)
	}
}
