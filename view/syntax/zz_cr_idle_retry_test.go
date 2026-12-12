package syntax

import (
	"sync/atomic"
	"testing"
	"time"
)

// Q1 (the front's ruling, 2026-12-04): a paused file "tries again after a
// pause". An idle editor draws no frames (the caret stops blinking after
// 15 s: view/editor.go blinkIdleStop), so nobody calls Tokens once the pause
// is over. The service is the only one that knows retryAt: it must ask for a
// frame (its wake) when the pause ends, or the colours stay off until the
// person next types or moves, however long that is.
//
// Wall time: the clock is real (the retry must really come), the scan
// durations are fake. Runs about retryStart (5 s).
func TestZZCR_IdlePauseEndWakes(t *testing.T) {
	clk := newFakeClock(SlowScan + 10*time.Millisecond)
	s := NewService(fnSource(whole))
	s.SetClock(nil, clk.dur) // real now, fake scan time

	var wakes atomic.Int32
	s.SetWake(func() { wakes.Add(1) })

	b := newBuf("abc")
	s.Tokens(b, "f.x")
	s.Wait(b)
	appendText(t, b, "d")
	s.Tokens(b, "f.x")
	s.Wait(b)
	paused := time.Now()
	if s.Tokens(b, "f.x") != nil {
		t.Fatal("premise: two slow scans should pause the colours")
	}
	base := wakes.Load()
	clk.setDur(SlowScan / 2) // the load is gone: the retry would succeed

	// Idle: no Tokens, no edits, no frames. Only the service can wake us.
	deadline := paused.Add(retryStart + 1500*time.Millisecond)
	for time.Now().Before(deadline) && wakes.Load() == base {
		time.Sleep(20 * time.Millisecond)
	}
	if wakes.Load() == base {
		t.Fatalf("pause of %v ended %v ago on an idle editor and no wake asked for a frame: "+
			"nothing calls Tokens, colours stay off until the next key (note %q)",
			retryStart, time.Since(paused)-retryStart, s.Note(b))
	}
	if at := time.Since(paused); at < retryStart-50*time.Millisecond {
		t.Fatalf("woke %v after the pause began, before its %v end", at, retryStart)
	}
	// The frame the wake asks for retries, and the colours come back.
	s.Tokens(b, "f.x")
	s.Wait(b)
	if tk := s.Tokens(b, "f.x"); tk == nil || tk.Rev() != b.Snapshot().Rev() {
		t.Fatalf("frame after the wake did not bring colours back: note %q", s.Note(b))
	}
}
