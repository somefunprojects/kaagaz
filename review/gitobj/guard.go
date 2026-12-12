package gitobj

import (
	"errors"
	"fmt"
	"io"
	"reflect"
	"runtime/debug"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/safego"
)

// GuardValue runs f under b's time limit and returns what f returned, its
// error included. It gives up with ErrTimeout after IOTimeout, with ErrBudget
// when the budget's deadline comes first, or with the context's error; it
// then returns T's zero value, and f keeps running in its goroutine.
//
// f hands its result back only through its return values: it must not
// write to a variable outside itself. A write the caller reads after a
// give-up races with f, which is why there is no form that takes a closure
// writing the caller's variables (a race seen in wsfacts' readObject).
// A goroutine GuardValue may abandon must own everything it touches; the caller closes nothing it still holds.
//
// An abandoned call is cut off from the caller:
//   - what it returns is dropped, and closed first when it is an io.Closer
//     (an opened file or directory does not leak);
//   - it may still charge b until it ends (R63): a stalled call can use the
//     load's budget up, which then ends as "budget used up";
//   - a panic in it is recovered and logged, not left to end the process.
//
// A panic in f (waited for or abandoned) marks git object reads dead for
// the process (R100, front's ruling: report and run): it is reported once
// (safego.ServiceDown), this call and every later one return ErrDead, and
// a result that lands after the death is dropped. Revive starts the
// service fresh (a new embedded editor does).
//
// A non-nil io.Closer that f returns together with an error is closed and
// the zero value returned: the caller does not keep a value with an error.
func GuardValue[T any](b *Budget, f func() (T, error)) (T, error) {
	var zero T
	if err := deadErr(); err != nil {
		return zero, err
	}
	g := gen.Load() // the service's generation this read belongs to
	limit := IOTimeout
	if b != nil {
		if err := b.Err(); err != nil {
			return zero, err
		}
		if left := time.Until(b.deadline); left < limit {
			limit = left
		}
	}
	type result struct {
		v     T
		err   error
		panic *GuardedPanic
	}
	// done is unbuffered: f's result is either taken here or, once this
	// gives up and closes abandoned, dropped by the goroutine. Nothing is
	// left in a buffer.
	done := make(chan result)
	abandoned := make(chan struct{})
	carried := diskguard.Carry()                                 // the caller waits: f's calls are the caller's (R102)
	safego.Go("gitobj: a guarded call", safego.Unowned, func() { // its caller has no owner to hand: shared code (R100)
		defer carried.As()()
		var r result
		func() {
			defer func() {
				if p := recover(); p != nil {
					r = result{panic: &GuardedPanic{Val: p, Stack: debug.Stack()}}
				}
			}()
			r.v, r.err = f()
		}()
		if r.err != nil && closeValue(r.v) {
			r.v = zero
		}
		select {
		case done <- r:
		case <-abandoned:
			closeValue(r.v)
			if r.panic != nil {
				die(r.panic)
			}
		}
	})
	t := time.NewTimer(limit)
	defer t.Stop()
	var ctxDone <-chan struct{}
	if b != nil {
		ctxDone = b.ctx.Done()
	}
	var err error
	select {
	case r := <-done:
		if r.panic != nil {
			die(r.panic)
			return zero, deadErr()
		}
		if err := handBack(g); err != nil { // it died (and perhaps restarted) while this ran: a late result is dropped
			closeValue(r.v)
			return zero, err
		}
		return r.v, r.err
	case <-ctxDone:
		err = b.ctx.Err()
	case <-t.C:
		err = ErrTimeout
		if limit < IOTimeout {
			b.done.Store(true)
			err = ErrBudget
		}
	}
	close(abandoned)
	return zero, err
}

// GuardEach runs f(0), f(1), ..., f(n-1) in order in one goroutine: n
// guarded calls for the cost of one hand-off. Each step keeps the limits
// GuardValue gives one call: the run gives up with ErrTimeout when the step
// under way has taken IOTimeout, with ErrBudget when b's deadline comes
// first, or with the context's error. A run of many quick steps never times
// out by its length: the limit restarts at each step (a directory of 50,000
// file stats is 50,000 limits, not one).
//
// It returns the results of the steps that ran, in order, and the error
// that stopped the rest: vals[i] is step i's for i < len(vals); every later
// step's is err (nil when all ran). As GuardValue does on entry, each step
// first checks that git object reads run and that b is not spent; after it,
// that they still run in its generation. A step stopped by one of those
// checks ends the run with that error. The results land when the run hands
// them back: as with GuardValue's, results landing after a death or a
// Revive are dropped (closed when io.Closers) and ErrDead returned, those of
// steps that ended before it too; on a give-up nothing is handed back.
//
// f follows GuardValue's rule: it hands its result back only through its
// return value and owns everything it touches. An abandoned run stops before
// its next step; what it returned is dropped, each closed first when an
// io.Closer; a panic in a step marks git object reads dead (R100) and ends
// the run with ErrDead, nothing handed back.
func GuardEach[T any](b *Budget, n int, f func(i int) T) ([]T, error) {
	if err := deadErr(); err != nil {
		return nil, err
	}
	if err := b.Err(); err != nil {
		return nil, err
	}
	if n <= 0 {
		return nil, nil
	}
	g := gen.Load()
	limit := IOTimeout
	type result struct {
		vals  []T
		err   error
		panic *GuardedPanic
	}
	done := make(chan result) // unbuffered, as GuardValue's
	abandoned := make(chan struct{})
	var stop atomic.Bool   // set on a give-up: the run ends before its next step
	var began atomic.Int64 // when the step under way began, in ns after t0
	t0 := time.Now()
	carried := diskguard.Carry()                                // the caller waits: f's calls are the caller's (R102)
	safego.Go("gitobj: a guarded run", safego.Unowned, func() { // its caller has no owner to hand: shared code (R100)
		defer carried.As()()
		r := result{vals: make([]T, 0, n)}
		func() {
			defer func() {
				if p := recover(); p != nil {
					r.panic = &GuardedPanic{Val: p, Stack: debug.Stack()}
				}
			}()
			for i := 0; i < n && !stop.Load(); i++ {
				if r.err = deadErr(); r.err != nil {
					return
				}
				if r.err = b.Err(); r.err != nil {
					return
				}
				began.Store(int64(time.Since(t0)))
				v := f(i)
				if r.err = handBack(g); r.err != nil { // it died (and perhaps restarted) while this step ran
					closeValue(v)
					return
				}
				r.vals = append(r.vals, v)
			}
		}()
		select {
		case done <- r:
		case <-abandoned:
			for _, v := range r.vals {
				closeValue(v)
			}
			if r.panic != nil {
				die(r.panic)
			}
		}
	})
	// ends says when the step under way runs out of time, and whether b's
	// deadline (not IOTimeout) is what ends it.
	ends := func() (time.Time, bool) {
		at := t0.Add(time.Duration(began.Load()) + limit)
		if b != nil && b.deadline.Before(at) {
			return b.deadline, true
		}
		return at, false
	}
	at, _ := ends()
	t := time.NewTimer(time.Until(at))
	defer t.Stop()
	var ctxDone <-chan struct{}
	if b != nil {
		ctxDone = b.ctx.Done()
	}
	var err error
wait:
	for {
		select {
		case r := <-done:
			if r.panic != nil {
				die(r.panic)
			}
			if err := handBack(g); err != nil { // the results land after a death (a step's panic included) or a Revive: dropped
				for _, v := range r.vals {
					closeValue(v)
				}
				return nil, err
			}
			return r.vals, r.err
		case <-ctxDone:
			err = b.ctx.Err()
			break wait
		case <-t.C:
			at, budget := ends()
			if left := time.Until(at); left > 0 { // a later step is under way: its own limit
				t.Reset(left)
				continue
			}
			err = ErrTimeout
			if budget {
				b.done.Store(true)
				err = ErrBudget
			}
			break wait
		}
	}
	stop.Store(true)
	close(abandoned)
	return nil, err
}

// ErrDead: git object reads stopped for this process after a panic in one
// (the error names the panic). Revive starts them again.
var ErrDead = errors.New("git object reads stopped after an internal error")

// dead is the panic git object reads stopped on; nil while they run.
var dead atomic.Pointer[GuardedPanic]

// deadErr is ErrDead with the panic, or nil.
func deadErr() error {
	if p := dead.Load(); p != nil {
		return fmt.Errorf("%w (%v)", ErrDead, p.Val)
	}
	return nil
}

// die marks git object reads dead on p, reported once.
func die(p *GuardedPanic) {
	if dead.CompareAndSwap(nil, p) {
		safego.ServiceDown("git object reads", "gitobj: a guarded call", p.Val, p.Stack)
	}
}

// gen is the service's generation: Revive starts a new one.
var gen atomic.Uint64

// handBack is the one check every result passes as it is handed back: the
// service still runs, in the generation the read began in. A read from
// before a death, landing after a Revive, is the dead service's.
func handBack(g uint64) error {
	if err := deadErr(); err != nil {
		return err
	}
	if gen.Load() != g {
		return fmt.Errorf("%w (a read from before git object reads were restarted)", ErrDead)
	}
	return nil
}

// Revive starts git object reads again after they stopped (ErrDead): a host
// call or a new editor does it, never the service by itself. It starts a
// new generation: reads still under way from before are dropped as they land.
func Revive() {
	if dead.Load() == nil {
		return // running: nothing to restart, and reads under way are this generation's
	}
	gen.Add(1)
	dead.Store(nil)
}

// GuardedPanic is a panic in a guarded call: what git object reads stopped
// on (ErrDead). Stack is the stack of the goroutine that panicked.
type GuardedPanic struct {
	Val   any
	Stack []byte
}

func (p *GuardedPanic) Error() string { return fmt.Sprintf("panic in a guarded call: %v", p.Val) }

// Unwrap returns the panic's value when it is an error.
func (p *GuardedPanic) Unwrap() error {
	err, _ := p.Val.(error)
	return err
}

// closeValue closes v when it is a non-nil io.Closer, and says whether it
// was one.
func closeValue(v any) bool {
	c, ok := v.(io.Closer)
	if !ok || isNil(v) {
		return false
	}
	c.Close()
	return true
}

// isNil reports whether v is a nil pointer, interface, map, slice, channel
// or function: a nil result has nothing to close.
func isNil(v any) bool {
	if v == nil {
		return true
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Chan, reflect.Func:
		return rv.IsNil()
	}
	return false
}
