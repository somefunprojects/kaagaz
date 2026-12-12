package keyhook

import (
	"sync/atomic"
	"testing"
)

// R100 (front's ruling): a panic in the key hook marks it dead for the
// process: the key goes AppKit's way (0), later keys never reach the hook,
// and Revive (a new view) starts it again. The process goes on.
func TestPanicStopsTheHookUntilRevived(t *testing.T) {
	t.Cleanup(func() { current.Store(nil); Revive() })
	var calls atomic.Int32
	fn := Func(func(Key) Decision {
		if calls.Add(1) == 1 {
			panic("key hook bug")
		}
		return Consume
	})
	current.Store(&fn)
	if got := keyDown(0, 0, false, "a", false, 0); got != 0 {
		t.Fatalf("the panicking key went %d, want 0 (AppKit's way)", got)
	}
	if got := keyDown(0, 0, false, "b", false, 0); got != 0 || calls.Load() != 1 {
		t.Fatalf("after the panic: %d with %d calls, want 0 with the hook not asked again", got, calls.Load())
	}
	Revive()
	if got := keyDown(0, 0, false, "c", false, 0); got != 1 || calls.Load() != 2 {
		t.Fatalf("after Revive: %d with %d calls, want 1 (consumed) from the hook", got, calls.Load())
	}
}
