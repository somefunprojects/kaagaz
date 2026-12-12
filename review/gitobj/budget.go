package gitobj

import (
	"context"
	"errors"
	"sync/atomic"
	"time"
)

// ErrBudget is returned once the deadline or the work budget of a Budget is
// used up: what was being examined is unknown, and the caller must show
// that.
var ErrBudget = errors.New("the time or work budget of this load is used up")

// Budget is the one deadline and the one work budget of a load. Every loop
// over data the reviewed party wrote (objects read, bytes inflated, tree and
// directory entries, ignore patterns matched, nested repositories) draws on
// it with Spend, and every file system call that can stall runs under
// GuardValue with it. When it is used up every further Spend and GuardValue
// fails with
// ErrBudget, so the whole of a load ends within the deadline whatever the
// number of slow or huge things in the tree.
//
// A nil *Budget bounds single calls only (IOTimeout); the ledger never
// passes one.
type Budget struct {
	ctx      context.Context
	deadline time.Time
	steps    atomic.Int64
	spends   atomic.Int64
	done     atomic.Bool
}

// Default limits of a Budget.
const (
	DefaultMaxTime = 10 * time.Minute
	// DefaultMaxWork is in steps: about one step per entry, pattern state
	// or 64 bytes inflated.
	DefaultMaxWork = 1 << 36
)

// NewBudget returns a budget that ends when ctx does, after maxTime, or
// after maxWork steps. Zero means the default.
func NewBudget(ctx context.Context, maxTime time.Duration, maxWork int64) *Budget {
	if maxTime <= 0 {
		maxTime = DefaultMaxTime
	}
	if maxWork <= 0 {
		maxWork = DefaultMaxWork
	}
	b := &Budget{ctx: ctx, deadline: time.Now().Add(maxTime)}
	b.steps.Store(maxWork)
	return b
}

// Spend takes n steps from the budget.
func (b *Budget) Spend(n int64) error {
	if b == nil {
		return nil
	}
	if b.done.Load() {
		return ErrBudget
	}
	if b.steps.Add(-n) < 0 {
		b.done.Store(true)
		return ErrBudget
	}
	// The clock is looked at on large spends and on every 256th small one.
	if n >= 256 || b.spends.Add(1)&255 == 0 {
		return b.Err()
	}
	return nil
}

// Err returns ErrBudget if the budget is used up, the context's error if it
// is done, and nil otherwise.
func (b *Budget) Err() error {
	if b == nil {
		return nil
	}
	if b.done.Load() {
		return ErrBudget
	}
	if err := b.ctx.Err(); err != nil {
		return err
	}
	if time.Now().After(b.deadline) {
		b.done.Store(true)
		return ErrBudget
	}
	return nil
}

// Deadline returns the budget's deadline; ok is false for a nil budget.
// A wait inside a load (a pause between passes) ends at it, so that waiting
// draws on the same deadline as work.
func (b *Budget) Deadline() (deadline time.Time, ok bool) {
	if b == nil {
		return time.Time{}, false
	}
	return b.deadline, true
}

// Exhausted reports whether the budget was used up at some point: the load
// then left things unexamined.
func (b *Budget) Exhausted() bool { return b != nil && b.done.Load() }

// Exhaust marks the budget used up: a caller with a limit of its own that
// was passed reports it through the load's one budget.
func (b *Budget) Exhaust() {
	if b != nil {
		b.done.Store(true)
	}
}
