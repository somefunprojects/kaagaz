package agentport

import (
	"sync"
	"testing"
	"time"
)

// FakeSilence is a clock for the Outbox silence timer that moves only when
// a test moves it, so silence tests count ticks instead of waiting.
type FakeSilence struct {
	mu    sync.Mutex
	now   time.Time
	tick  chan time.Time
	asked int // how many Outboxes took this clock for a silence timer
}

// UseFakeSilence makes every Outbox created until the test ends run its
// silence timer on one fake clock.
func UseFakeSilence(t testing.TB) *FakeSilence {
	c := &FakeSilence{now: time.Unix(1_000_000, 0), tick: make(chan time.Time)}
	old := silenceClock
	silenceClock = func(time.Duration) (func() time.Time, <-chan time.Time, func()) {
		c.mu.Lock()
		c.asked++
		c.mu.Unlock()
		return c.Now, c.tick, func() {}
	}
	t.Cleanup(func() { silenceClock = old })
	return c
}

// Now is the fake time.
func (c *FakeSilence) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Asked is how many Outboxes started a silence timer on c.
func (c *FakeSilence) Asked() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.asked
}

// Advance moves the clock by d and returns once the silence timer has
// looked at the new time: the timer takes the second tick only after it
// has finished with the first.
func (c *FakeSilence) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	now := c.now
	c.mu.Unlock()
	c.tick <- now
	c.tick <- now
}
