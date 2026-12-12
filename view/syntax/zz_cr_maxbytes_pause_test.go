package syntax

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// Q2: the pause is reset only by a scan under budget (or a reopen). Text
// that goes over MaxBytes and comes back (a big paste, then undo) is
// neither: the slow file should stay paused until retryAt, and its next slow
// scan should not count as a fresh start.
func TestZZCR_OverMaxBytesAndBackKeepsPause(t *testing.T) {
	defer func(n int) { MaxBytes = n }(MaxBytes)
	MaxBytes = 16
	clk := newFakeClock(SlowScan + 10*time.Millisecond)
	var scans atomic.Int32
	s := NewService(fnSource(func(ctx context.Context, snap *buffer.Snapshot, p Tokens) (Tokens, error) {
		scans.Add(1)
		return whole(ctx, snap, p)
	}))
	s.SetClock(clk.now, clk.dur)

	b := newBuf("abc")
	s.Tokens(b, "f.x")
	s.Wait(b)
	appendText(t, b, "d")
	s.Tokens(b, "f.x")
	s.Wait(b)
	if s.Tokens(b, "f.x") != nil {
		t.Fatal("premise: paused")
	}
	n0 := scans.Load()

	// Paste past MaxBytes, a frame, then take it out again.
	appendText(t, b, "0123456789abcdef")
	s.Tokens(b, "f.x")
	s.Wait(b)
	snap := b.Snapshot()
	n := snap.Text().Len()
	cs, err := change.New(n, change.Replace{Start: 4, End: n, Text: ""})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Apply(buffer.Tx{Actor: 1, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}

	clk.advance(time.Second) // well inside the 5 s pause
	s.Tokens(b, "f.x")
	s.Wait(b)
	if got := scans.Load(); got != n0 {
		t.Errorf("going over MaxBytes and back cleared the pause: a scan ran 1 s into a 5 s pause (scans %d, want %d)", got, n0)
	}
}
