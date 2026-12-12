package syntax

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

type fakeTimer struct {
	at      time.Time
	fn      func()
	stopped bool
}

type fakeClock struct {
	mu      sync.Mutex
	cur     time.Time
	scanDur time.Duration
	timers  []*fakeTimer
}

func newFakeClock(dur time.Duration) *fakeClock {
	return &fakeClock{
		cur:     time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC),
		scanDur: dur,
	}
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur
}

func (c *fakeClock) dur() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.scanDur
}

func (c *fakeClock) after(d time.Duration, fn func()) func() {
	c.mu.Lock()
	tm := &fakeTimer{at: c.cur.Add(d), fn: fn}
	c.timers = append(c.timers, tm)
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		tm.stopped = true
		c.mu.Unlock()
	}
}

func (c *fakeClock) pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, tm := range c.timers {
		if !tm.stopped {
			n++
		}
	}
	return n
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.cur = c.cur.Add(d)
	var due []*fakeTimer
	kept := c.timers[:0]
	for _, tm := range c.timers {
		if tm.stopped {
			continue
		}
		if !c.cur.Before(tm.at) {
			tm.stopped = true
			due = append(due, tm)
		} else {
			kept = append(kept, tm)
		}
	}
	c.timers = kept
	c.mu.Unlock()
	for _, tm := range due {
		tm.fn()
	}
}

func (c *fakeClock) setDur(d time.Duration) {
	c.mu.Lock()
	c.scanDur = d
	c.mu.Unlock()
}

func TestSlowBackoffAndRecovery(t *testing.T) {
	slow := SlowScan + 10*time.Millisecond
	fast := SlowScan / 2
	clk := newFakeClock(slow)

	var scans atomic.Int32
	s := NewService(fnSource(func(ctx context.Context, snap *buffer.Snapshot, p Tokens) (Tokens, error) {
		scans.Add(1)
		return whole(ctx, snap, p)
	}))
	s.SetClock(clk.now, clk.dur)
	s.SetAfter(clk.after)

	b := newBuf("abc")

	// First slow scan: colours stay on.
	s.Tokens(b, "f.x")
	s.Wait(b)
	if tk := s.Tokens(b, "f.x"); tk == nil {
		t.Fatalf("off after one slow scan (note %q)", s.Note(b))
	}
	if scans.Load() != 1 || clk.pending() != 0 {
		t.Fatalf("scans %d pending %d, want 1 and 0", scans.Load(), clk.pending())
	}

	// Second slow scan in a row: colours pause for 5s with one wake timer.
	appendText(t, b, "d")
	s.Tokens(b, "f.x")
	s.Wait(b)
	if tk := s.Tokens(b, "f.x"); tk != nil {
		t.Fatalf("still on after two slow scans: %v", tk)
	}
	if got, want := s.Note(b), "colours paused · retry in 5s"; got != want {
		t.Fatalf("note = %q, want %q", got, want)
	}
	if scans.Load() != 2 || clk.pending() != 1 {
		t.Fatalf("scans %d pending %d, want 2 and 1", scans.Load(), clk.pending())
	}

	// Verify countdown note mid-pause and no early retry.
	clk.advance(2 * time.Second)
	if got, want := s.Note(b), "colours paused · retry in 3s"; got != want {
		t.Fatalf("mid-pause note = %q, want %q", got, want)
	}
	if tk := s.Tokens(b, "f.x"); tk != nil {
		t.Fatal("returned tokens during pause")
	}
	s.Wait(b)
	if scans.Load() != 2 {
		t.Fatalf("retried early: scans %d, want 2", scans.Load())
	}

	// Backoff schedule on repeated slow retries: 5s -> 10s -> 20s -> 40s -> 80s (1m20s) -> 2m -> 2m.
	steps := []struct {
		waitBefore time.Duration // remaining time to reach retryAt
		wantNote   string
		nextPause  time.Duration
	}{
		{3 * time.Second, "colours paused · retry in 10s", 10 * time.Second},
		{10 * time.Second, "colours paused · retry in 20s", 20 * time.Second},
		{20 * time.Second, "colours paused · retry in 40s", 40 * time.Second},
		{40 * time.Second, "colours paused · retry in 1m20s", 80 * time.Second},
		{80 * time.Second, "colours paused · retry in 2m", 2 * time.Minute},
		{2 * time.Minute, "colours paused · retry in 2m", 2 * time.Minute},
	}

	wantScans := int32(2)
	for i, step := range steps {
		// 1ms before deadline: still paused, no scan starts.
		clk.advance(step.waitBefore - time.Millisecond)
		if tk := s.Tokens(b, "f.x"); tk != nil {
			t.Fatalf("step %d: returned tokens before deadline", i)
		}
		s.Wait(b)
		if scans.Load() != wantScans {
			t.Fatalf("step %d: retried 1ms early (scans %d, want %d)", i, scans.Load(), wantScans)
		}

		// Reach deadline: retry runs and fails slow -> next pause doubles (capped at 2m).
		clk.advance(time.Millisecond)
		if got, want := s.Note(b), "colours paused · retry now"; got != want {
			t.Fatalf("step %d: due note = %q, want %q", i, got, want)
		}
		s.Tokens(b, "f.x")
		s.Wait(b)
		wantScans++
		if scans.Load() != wantScans {
			t.Fatalf("step %d: scans %d, want %d", i, scans.Load(), wantScans)
		}
		if tk := s.Tokens(b, "f.x"); tk != nil {
			t.Fatalf("step %d: tokens on after slow retry", i)
		}
		if got := s.Note(b); got != step.wantNote {
			t.Fatalf("step %d: note = %q, want %q", i, got, step.wantNote)
		}
		if clk.pending() != 1 {
			t.Fatalf("step %d: pending timers = %d, want 1", i, clk.pending())
		}
	}

	// Fast retry at the next deadline turns colours back on and resets the pause.
	clk.setDur(fast)
	clk.advance(2 * time.Minute)
	s.Tokens(b, "f.x")
	s.Wait(b)
	wantScans++
	tk := s.Tokens(b, "f.x")
	if tk == nil || tk.Rev() != b.Snapshot().Rev() {
		t.Fatalf("colours did not recover after fast retry: tk=%v note=%q", tk, s.Note(b))
	}
	if note := s.Note(b); note != "" {
		t.Fatalf("note after recovery = %q, want empty", note)
	}
	if scans.Load() != wantScans || clk.pending() != 0 {
		t.Fatalf("scans %d pending %d, want %d and 0", scans.Load(), clk.pending(), wantScans)
	}

	// After recovery, one slow scan keeps colours on; a second pauses at 5s again (reset).
	clk.setDur(slow)
	appendText(t, b, "e")
	s.Tokens(b, "f.x")
	s.Wait(b)
	if tk := s.Tokens(b, "f.x"); tk == nil || tk.Rev() != b.Snapshot().Rev() {
		t.Fatalf("paused after single slow scan post-recovery: tk=%v note=%q", tk, s.Note(b))
	}

	appendText(t, b, "f")
	s.Tokens(b, "f.x")
	s.Wait(b)
	if tk := s.Tokens(b, "f.x"); tk != nil {
		t.Fatal("not paused after two slow scans post-recovery")
	}
	if got, want := s.Note(b), "colours paused · retry in 5s"; got != want {
		t.Fatalf("pause not reset after recovery: note = %q, want %q", got, want)
	}
}

func TestIdlePauseEndWakesFakeClock(t *testing.T) {
	slow := SlowScan + 10*time.Millisecond
	fast := SlowScan / 2
	clk := newFakeClock(slow)

	var wakes atomic.Int32
	s := NewService(fnSource(whole))
	s.SetClock(clk.now, clk.dur)
	s.SetAfter(clk.after)
	s.SetWake(func() { wakes.Add(1) })

	b := newBuf("abc")
	s.Tokens(b, "f.x")
	s.Wait(b)
	appendText(t, b, "d")
	s.Tokens(b, "f.x")
	s.Wait(b)
	if s.Tokens(b, "f.x") != nil {
		t.Fatal("expected pause after two slow scans")
	}
	if clk.pending() != 1 {
		t.Fatalf("pending timers = %d, want 1", clk.pending())
	}

	// Idle until 1ms before retryAt: no wake fires.
	base := wakes.Load()
	clk.advance(retryStart - time.Millisecond)
	if wakes.Load() != base {
		t.Fatalf("woke early: %d -> %d", base, wakes.Load())
	}

	// At retryAt: wake fires once on an idle editor, then slow retry re-arms one 10s timer.
	clk.advance(time.Millisecond)
	if wakes.Load() != base+1 {
		t.Fatalf("did not wake at retryAt: %d -> %d", base, wakes.Load())
	}
	if clk.pending() != 0 {
		t.Fatalf("pending after fire = %d, want 0", clk.pending())
	}
	s.Tokens(b, "f.x")
	s.Wait(b)
	if clk.pending() != 1 {
		t.Fatalf("pending after second pause = %d, want 1", clk.pending())
	}

	// Next idle wake after 10s recovers colours when load is gone.
	clk.setDur(fast)
	base = wakes.Load()
	clk.advance(10 * time.Second)
	if wakes.Load() != base+1 {
		t.Fatalf("did not wake after doubled pause: %d -> %d", base, wakes.Load())
	}
	s.Tokens(b, "f.x")
	s.Wait(b)
	if tk := s.Tokens(b, "f.x"); tk == nil || tk.Rev() != b.Snapshot().Rev() {
		t.Fatalf("colours did not recover after idle wake: tk=%v note=%q", tk, s.Note(b))
	}
	if clk.pending() != 0 {
		t.Fatalf("pending after recovery = %d, want 0", clk.pending())
	}
}

func TestPauseTimerStoppedOnForgetCloseAndGC(t *testing.T) {
	slow := SlowScan + 10*time.Millisecond
	clk := newFakeClock(slow)

	var wakes atomic.Int32
	s := NewService(fnSource(whole))
	s.SetClock(clk.now, clk.dur)
	s.SetAfter(clk.after)
	s.SetWake(func() { wakes.Add(1) })

	pauseBuf := func() *buffer.Buffer {
		b := newBuf("abc")
		s.Tokens(b, "f.x")
		s.Wait(b)
		appendText(t, b, "d")
		s.Tokens(b, "f.x")
		s.Wait(b)
		return b
	}

	// Forget stops the timer and suppresses the wake.
	b1 := pauseBuf()
	if clk.pending() != 1 {
		t.Fatalf("pending = %d, want 1", clk.pending())
	}
	s.Forget(b1)
	if clk.pending() != 0 {
		t.Fatalf("pending after Forget = %d, want 0", clk.pending())
	}
	base := wakes.Load()
	clk.advance(retryCap)
	if wakes.Load() != base {
		t.Fatalf("wake fired after Forget: %d -> %d", base, wakes.Load())
	}

	// Close stops all pending timers and suppresses wakes.
	_ = pauseBuf()
	_ = pauseBuf()
	if clk.pending() != 2 {
		t.Fatalf("pending for 2 paused buffers = %d, want 2", clk.pending())
	}
	s.Close()
	if clk.pending() != 0 {
		t.Fatalf("pending after Close = %d, want 0", clk.pending())
	}
	base = wakes.Load()
	clk.advance(retryCap)
	if wakes.Load() != base {
		t.Fatalf("wake fired after Close: %d -> %d", base, wakes.Load())
	}

	// A pending timer holds only weak pointers and does not pin an unreferenced buffer.
	p := func() weak.Pointer[buffer.Buffer] {
		b := pauseBuf()
		return weak.Make(b)
	}()
	if !revFreed(p) {
		t.Fatal("pending retry timer pinned an unreachable buffer")
	}
	for range 20 {
		if clk.pending() == 0 {
			break
		}
		runtime.GC()
		runtime.Gosched()
	}
}

func TestFastScanResetsSlowStreak(t *testing.T) {
	slow := SlowScan + 10*time.Millisecond
	fast := SlowScan / 2
	clk := newFakeClock(slow)

	s := NewService(fnSource(whole))
	s.SetClock(clk.now, clk.dur)
	s.SetAfter(clk.after)

	b := newBuf("a")
	s.Tokens(b, "f.x")
	s.Wait(b)

	clk.setDur(fast)
	appendText(t, b, "b")
	s.Tokens(b, "f.x")
	s.Wait(b)

	clk.setDur(slow)
	appendText(t, b, "c")
	s.Tokens(b, "f.x")
	s.Wait(b)

	if tk := s.Tokens(b, "f.x"); tk == nil || tk.Rev() != b.Snapshot().Rev() {
		t.Fatalf("interrupted slow streak paused colours: tk=%v note=%q", tk, s.Note(b))
	}
}

func TestReopenRetriesAtOnce(t *testing.T) {
	slow := SlowScan + 10*time.Millisecond
	fast := SlowScan / 2
	clk := newFakeClock(slow)

	s := NewService(fnSource(whole))
	s.SetClock(clk.now, clk.dur)
	s.SetAfter(clk.after)

	// Pause b1 with two slow scans.
	b1 := newBuf("abc")
	s.Tokens(b1, "f.x")
	s.Wait(b1)
	appendText(t, b1, "d")
	s.Tokens(b1, "f.x")
	s.Wait(b1)
	if s.Tokens(b1, "f.x") != nil {
		t.Fatal("b1 should be paused")
	}

	// Without advancing the clock, reopening as a new buffer retries immediately.
	clk.setDur(fast)
	b2 := newBuf("abcd")
	s.Tokens(b2, "f.x")
	s.Wait(b2)
	if tk := s.Tokens(b2, "f.x"); tk == nil || tk.Rev() != b2.Snapshot().Rev() {
		t.Fatalf("reopened buffer did not scan at once: tk=%v note=%q", tk, s.Note(b2))
	}

	// Forgetting b1 and requesting Tokens again also retries at once without advancing the clock.
	s.Forget(b1)
	s.Tokens(b1, "f.x")
	s.Wait(b1)
	if tk := s.Tokens(b1, "f.x"); tk == nil || tk.Rev() != b1.Snapshot().Rev() {
		t.Fatalf("forgotten buffer did not scan at once: tk=%v note=%q", tk, s.Note(b1))
	}
}

func TestMaxBytesStaysOffForGood(t *testing.T) {
	defer func(n int) { MaxBytes = n }(MaxBytes)
	MaxBytes = 8
	clk := newFakeClock(SlowScan / 2)

	var scans atomic.Int32
	s := NewService(fnSource(func(ctx context.Context, snap *buffer.Snapshot, p Tokens) (Tokens, error) {
		scans.Add(1)
		return whole(ctx, snap, p)
	}))
	s.SetClock(clk.now, clk.dur)
	s.SetAfter(clk.after)

	b := newBuf("0123456789")
	for _, adv := range []time.Duration{0, 5 * time.Second, 2 * time.Minute, time.Hour} {
		clk.advance(adv)
		if tk := s.Tokens(b, "f.x"); tk != nil {
			t.Fatalf("after +%v: got tokens over MaxBytes", adv)
		}
		s.Wait(b)
		if scans.Load() != 0 {
			t.Fatalf("after +%v: started scan over MaxBytes (%d)", adv, scans.Load())
		}
		if note := s.Note(b); !strings.Contains(note, "over 8 bytes") {
			t.Fatalf("after +%v: note = %q, want MaxBytes limit", adv, note)
		}
	}

	// A paused buffer that grows past MaxBytes stays off for MaxBytes and never retries on the clock.
	clk.setDur(SlowScan + 10*time.Millisecond)
	small := newBuf("abc")
	s.Tokens(small, "f.x")
	s.Wait(small)
	appendText(t, small, "d")
	s.Tokens(small, "f.x")
	s.Wait(small)
	if !strings.Contains(s.Note(small), "colours paused") {
		t.Fatalf("expected paused note, got %q", s.Note(small))
	}
	appendText(t, small, "0123456789")
	beforeScans := scans.Load()
	clk.advance(time.Hour)
	if tk := s.Tokens(small, "f.x"); tk != nil {
		t.Fatal("returned tokens after growing past MaxBytes")
	}
	s.Wait(small)
	if scans.Load() != beforeScans {
		t.Fatalf("retried scan after growing past MaxBytes")
	}
	if note := s.Note(small); !strings.Contains(note, "over 8 bytes") {
		t.Fatalf("note = %q, want MaxBytes note", note)
	}
}
