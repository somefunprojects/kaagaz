package gitobj

import (
	"errors"
	"testing"
	"time"
)

// A GuardEach call under way when git object reads die and are restarted
// (Revive) lands after the generation change: results it buffered before the
// death must be dropped (and closed if io.Closer), never handed back after
// Revive as live results.
func TestZZWalkGuard1ReviveDropsPreDeathResults(t *testing.T) {
	t.Cleanup(Revive)
	inStep1 := make(chan struct{})
	release := make(chan struct{})

	closers := []*closer{
		{closed: make(chan struct{})},
		{closed: make(chan struct{})},
		{closed: make(chan struct{})},
	}

	type out struct {
		vals []*closer
		err  error
	}
	done := make(chan out, 1)
	go func() {
		vals, err := GuardEach(nil, 3, func(i int) *closer {
			if i == 1 {
				close(inStep1)
				<-release
			}
			return closers[i]
		})
		done <- out{vals, err}
	}()

	<-inStep1
	if _, err := GuardValue(nil, func() (int, error) { panic("death during GuardEach") }); !errors.Is(err, ErrDead) {
		close(release)
		t.Fatalf("panicking read: %v, want ErrDead", err)
	}
	Revive()
	close(release)

	res := <-done
	if !errors.Is(res.err, ErrDead) {
		t.Fatalf("GuardEach err = %v, want ErrDead", res.err)
	}
	if len(res.vals) != 0 {
		t.Fatalf("GuardEach returned %d pre-death result(s) after Revive; want 0 (dropped)", len(res.vals))
	}
	for i := range 2 {
		select {
		case <-closers[i].closed:
		case <-time.After(2 * time.Second):
			t.Fatalf("step %d closer was not closed when GuardEach landed after death + Revive", i)
		}
	}
}
