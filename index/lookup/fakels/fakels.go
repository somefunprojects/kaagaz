// Package fakels is a scriptable lookup.Answerer for tests: per location
// an answer, an error, or a block until the call's context ends. It
// records every call.
package fakels

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// Reply is what one location answers.
type Reply struct {
	Answer lookup.Answer
	Err    error
	Block  bool // block until ctx ends, then return ctx.Err()
}

// Call is one recorded call.
type Call struct {
	Method    string // "def", "refs"
	At        lookup.Loc
	Cancelled bool // the call's ctx had ended when it returned
	Deadline  bool // the call's ctx had a deadline
	Budget    float64
}

// LS is the fake. Its zero value answers every call with ErrOff.
type LS struct {
	mu      sync.Mutex
	replies map[string]Reply
	Any     *Reply // answers a location with no reply of its own
	calls   []Call
}

func key(m string, l lookup.Loc) string { return fmt.Sprintf("%s %s:%d:%d", m, l.Path, l.Line, l.Col) }

// On scripts the reply of method ("def" or "refs") at l.
func (f *LS) On(method string, l lookup.Loc, r Reply) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.replies == nil {
		f.replies = map[string]Reply{}
	}
	f.replies[key(method, l)] = r
}

// Calls returns the recorded calls.
func (f *LS) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Call(nil), f.calls...)
}

func (f *LS) answer(ctx context.Context, m string, at lookup.Loc) (lookup.Answer, error) {
	f.mu.Lock()
	r, ok := f.replies[key(m, at)]
	if !ok && f.Any != nil {
		r, ok = *f.Any, true
	}
	f.mu.Unlock()
	if !ok {
		r = Reply{Err: lookup.ErrOff}
	}
	if r.Block {
		<-ctx.Done()
		r = Reply{Err: ctx.Err()}
	}
	d, hasD := ctx.Deadline()
	c := Call{Method: m, At: at, Cancelled: ctx.Err() != nil, Deadline: hasD}
	if hasD {
		c.Budget = d.Sub(timeNow()).Seconds()
	}
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
	return r.Answer, r.Err
}

func (f *LS) Definition(ctx context.Context, at lookup.Loc, _ *workspace.Snapshot) (lookup.Answer, error) {
	return f.answer(ctx, "def", at)
}

func (f *LS) References(ctx context.Context, at lookup.Loc, _ *workspace.Snapshot) (lookup.Answer, error) {
	return f.answer(ctx, "refs", at)
}

var _ lookup.Answerer = (*LS)(nil)

var timeNow = time.Now
