package diffcore

import (
	"context"
	"time"
)

// budget bounds the work of one Diff call. Algorithms call spend as they go
// and, once it returns false, stop refining and report what is left as
// whole replacements.
type budget struct {
	ctx      context.Context
	deadline time.Time // zero: none
	limit    int64     // zero: none
	spent    int64
	free     int64 // work in the mandatory linear passes; see tally
	next     int64 // spent value at which to next check the clock
	done     bool
}

// clockEvery is how much work passes between clock and context checks.
// Reading the clock costs tens of nanoseconds; a step costs about one.
const clockEvery = 1 << 14

// now is the clock; tests replace it to count reads instead of timing.
var now = time.Now

func newBudget(ctx context.Context, o Options) *budget {
	b := &budget{ctx: ctx, limit: o.MaxCost}
	if o.Deadline > 0 {
		b.deadline = now().Add(o.Deadline)
	}
	return b
}

// spend records n steps of work and reports whether the budget still allows
// more. Once it returns false it always does.
func (b *budget) spend(n int) bool {
	if b.done {
		return false
	}
	b.spent += int64(n)
	if b.limit > 0 && b.spent > b.limit {
		b.done = true
		return false
	}
	if b.spent >= b.next {
		b.next = b.spent + clockEvery
		if b.ctx.Err() != nil || !b.deadline.IsZero() && now().After(b.deadline) {
			b.done = true
			return false
		}
	}
	return true
}

// tally records n steps of work in a mandatory pass (exactness, edge
// trimming). That work runs whatever the budget says, so it is not charged
// against the limit or the deadline; it is counted so that tests can prove
// the whole pipeline linear by counting steps instead of timing it. b may be
// nil.
func (b *budget) tally(n int) {
	if b != nil {
		b.free += int64(n)
	}
}

// work is every step b has seen: spent and tallied.
func (b *budget) work() int64 { return b.spent + b.free }

// child returns a budget for an optional refinement, such as one hunk's inner
// edits, that may spend at most limit steps of b's remaining allowance. Call
// b.absorb(child) afterwards to charge the work to b.
func (b *budget) child(limit int64) *budget {
	c := &budget{ctx: b.ctx, deadline: b.deadline, limit: limit, done: b.done}
	if b.limit > 0 {
		c.limit = min(limit, b.limit-b.spent)
		if c.limit <= 0 {
			c.done = true
		}
	}
	return c
}

// absorb charges a child's work to b, and marks b done if the child stopped
// because of the shared deadline or context rather than its own limit.
func (b *budget) absorb(c *budget) {
	b.spent += c.spent
	b.free += c.free
	if b.done {
		return
	}
	switch {
	case b.limit > 0 && b.spent > b.limit:
		b.done = true
	case c.done && (b.ctx.Err() != nil || !b.deadline.IsZero() && now().After(b.deadline)):
		b.done = true
	}
}
