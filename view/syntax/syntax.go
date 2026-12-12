// Package syntax is the seam between the text view and whatever knows a
// language: a Source turns one revision of a buffer into Tokens (coloured
// byte ranges), and a Service runs sources off the UI goroutine and hands
// the painter the newest finished result without ever making it wait
// (note 12, section 6).
//
// Colour is annotation only. A source that blocks, fails or panics leaves
// the text plain and every frame on time.
package syntax

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"time"
	"weak"

	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// Class is what a token is; a theme maps it to a colour.
type Class uint8

const (
	Plain Class = iota
	Keyword
	String
	Comment
	Number
	Punct
	Name
	Type  // a type's name, declared or in a type position
	Func  // a function or method name, declared or called
	Field // a struct field or method selector, after "."
)

// Span is a classed byte range [From, To) of one revision's text.
type Span struct {
	From, To int
	Class    Class
}

// Tokens are the spans of one revision. Immutable.
type Tokens interface {
	Rev() buffer.Rev
	// Spans calls emit for the spans that meet [from, to), in order,
	// disjoint and clipped to that range. Bytes in no span are Plain.
	Spans(from, to int, emit func(Span))
	// Note is "" or the limit in force ("lexical only", ...).
	Note() string
}

// Source knows one or more languages.
type Source interface {
	Handles(path string) bool
	// Scan returns the tokens of snap. prev is the last result for the
	// same buffer, or nil. It runs off the UI goroutine and should return
	// soon after ctx is cancelled.
	Scan(ctx context.Context, snap *buffer.Snapshot, prev Tokens) (Tokens, error)
}

// The limits past which a buffer is left plain. Variables so that tests
// can lower them.
var (
	// MaxBytes is the largest text that is scanned.
	MaxBytes = 1 << 20
	// SlowScan is how long a scan may take; two in a row over it pause
	// the buffer's colours until a retry scan comes in under budget.
	SlowScan = 50 * time.Millisecond
)

const (
	retryStart = 5 * time.Second
	retryCap   = 2 * time.Minute
	notePaused = "colours paused"
)

// NewTokens returns Tokens over spans, which must be sorted and disjoint
// (spans that are empty, out of order or overlapping are dropped).
func NewTokens(rev buffer.Rev, spans []Span, note string) Tokens {
	out := make([]Span, 0, len(spans))
	end := 0
	for _, sp := range spans {
		if sp.From < end || sp.To <= sp.From {
			continue
		}
		out = append(out, sp)
		end = sp.To
	}
	return &tokens{rev: rev, spans: out, note: note}
}

type tokens struct {
	rev   buffer.Rev
	spans []Span
	note  string
}

func (t *tokens) Rev() buffer.Rev { return t.rev }
func (t *tokens) Note() string    { return t.note }

func (t *tokens) Spans(from, to int, emit func(Span)) {
	if from >= to {
		return
	}
	i := sort.Search(len(t.spans), func(i int) bool { return t.spans[i].To > from })
	for ; i < len(t.spans) && t.spans[i].From < to; i++ {
		sp := t.spans[i]
		sp.From, sp.To = max(sp.From, from), min(sp.To, to)
		emit(sp)
	}
}

// Service scans buffers in the background, one scan per buffer at a time.
// It is safe for concurrent use.
//
// A buffer's state lives from its first Tokens until Forget, which the
// owner calls when the last holder of the buffer lets it go (ui: release).
// The service never keeps a buffer alive by itself: its map is keyed by a
// weak pointer, and a buffer that becomes unreachable without a Forget (a
// holder that forgot to, or a Tokens of a buffer already forgotten) is
// dropped when the collector frees it.
type Service struct {
	sources []Source

	mu      sync.Mutex
	wake    func()
	onPanic func(what string, r any, stack []byte) // the owner's report (SetOnPanic); nil: safego.Unowned
	now     func() time.Time                       // clock (SetClock); nil: time.Now
	scanDur func() time.Duration                   // scan duration (SetClock); nil: measured around Scan
	after   func(time.Duration, func()) func()     // retry-wake timer (SetAfter); nil: time.AfterFunc
	bufs    map[weak.Pointer[buffer.Buffer]]*state
}

// SetClock sets the clock and scan-duration source used for SlowScan backoff
// (for tests). Passing nil for either keeps the default (time.Now and wall
// time around Scan).
func (s *Service) SetClock(now func() time.Time, scanDur func() time.Duration) {
	s.mu.Lock()
	s.now, s.scanDur = now, scanDur
	s.mu.Unlock()
}

// SetAfter sets the timer constructor used to wake the owner when a SlowScan
// pause ends (for tests). The returned function stops the timer. Passing nil
// restores time.AfterFunc.
func (s *Service) SetAfter(after func(time.Duration, func()) func()) {
	s.mu.Lock()
	s.after = after
	s.mu.Unlock()
}

// nowTime returns the current time. Called with s.mu held.
func (s *Service) nowTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// SetOnPanic gives the service its owner's report of a panic in a scan
// (R100: an embedded editor's host is told). The scan still finishes: the
// previous tokens stay.
func (s *Service) SetOnPanic(fn func(what string, r any, stack []byte)) {
	s.mu.Lock()
	s.onPanic = fn
	s.mu.Unlock()
}

type state struct {
	cleanup   runtime.Cleanup // drops this state when the buffer is freed; stopped by Forget
	tokens    Tokens
	note      string        // why colours are off or stale
	retryAt   time.Time     // next scan try while paused after slow scans; zero when on
	pause     time.Duration // current backoff pause (retryStart..retryCap); 0 when on
	stopTimer func()        // stops the pending retry-wake timer, if any
	slow      int           // scans over SlowScan in a row
	running   bool
	runRev    buffer.Rev
	cancel    context.CancelFunc
	done      chan struct{} // closed when the running scan ends
}

// NewService returns a service that asks sources in order.
func NewService(sources ...Source) *Service {
	return &Service{sources: sources, bufs: map[weak.Pointer[buffer.Buffer]]*state{}}
}

// SetWake sets the function called, off the UI goroutine, when a scan ends:
// it should ask for a frame.
func (s *Service) SetWake(fn func()) {
	s.mu.Lock()
	s.wake = fn
	s.mu.Unlock()
}

func (s *Service) source(path string) Source {
	for _, src := range s.sources {
		if src.Handles(path) {
			return src
		}
	}
	return nil
}

// Tokens returns the newest finished scan of b, whose revision is at most
// the buffer's head, or nil. It never blocks. If that scan is older than
// the head it starts one of the head, unless one is running: a running scan
// of an older revision is cancelled, and the next call after it has ended
// starts the new one.
func (s *Service) Tokens(b *buffer.Buffer, path string) Tokens {
	if s == nil || b == nil {
		return nil
	}
	src := s.source(path)
	if src == nil {
		return nil
	}
	snap := b.Snapshot()
	k := weak.Make(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.bufs[k]
	if st == nil {
		st = &state{}
		s.bufs[k] = st
		st.cleanup = runtime.AddCleanup(b, freed, freedKey{weak.Make(s), k})
	}
	if n := snap.Text().Len(); n > MaxBytes {
		st.note = fmt.Sprintf("no colours: the text is over %d bytes", MaxBytes)
		if st.running {
			st.cancel()
		}
		return nil
	}
	if !st.retryAt.IsZero() && s.nowTime().Before(st.retryAt) {
		st.note = notePaused
		return nil
	}
	if st.tokens != nil && st.tokens.Rev() == snap.Rev() {
		return st.tokens
	}
	switch {
	case st.running && st.runRev < snap.Rev():
		st.cancel() // the next call after it ends scans the head
	case !st.running:
		s.start(k, st, src, snap)
	}
	return st.tokens
}

// start runs one scan of snap. Called with s.mu held.
func (s *Service) start(k weak.Pointer[buffer.Buffer], st *state, src Source, snap *buffer.Snapshot) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	st.running, st.runRev, st.cancel, st.done = true, snap.Rev(), cancel, done
	prev := st.tokens
	nowFn, durFn := s.now, s.scanDur
	if nowFn == nil {
		nowFn = time.Now
	}
	var (
		toks Tokens
		err  = errors.New("the scanner failed (internal error)")
		took time.Duration
	)
	finish := func() {
		s.mu.Lock()
		cancelled := ctx.Err() != nil && err != nil
		cancel()
		if s.bufs[k] == st { // not forgotten meanwhile
			switch {
			case err == nil && toks != nil:
				if st.tokens == nil || toks.Rev() >= st.tokens.Rev() {
					st.tokens = toks
				}
				st.note = toks.Note()
				if took > SlowScan {
					if st.slow < 2 {
						st.slow++
					}
					if st.slow >= 2 {
						if st.pause == 0 {
							st.pause = retryStart
						} else {
							st.pause = min(st.pause*2, retryCap)
						}
						st.retryAt = s.nowTime().Add(st.pause)
						st.tokens = nil
						st.note = notePaused
						s.scheduleWake(k, st)
					}
				} else {
					st.slow = 0
					st.pause = 0
					st.retryAt = time.Time{}
					if st.stopTimer != nil {
						st.stopTimer()
						st.stopTimer = nil
					}
				}
			case !cancelled:
				msg := "no tokens"
				if err != nil {
					msg = err.Error()
				}
				st.note = "colours not updated: " + msg
			}
		}
		st.running, st.cancel = false, nil
		wake := s.wake
		close(done)
		s.mu.Unlock()
		if wake != nil {
			wake()
		}
	}
	report := s.onPanic // s.mu is held (start's caller)
	if report == nil {
		report = safego.Unowned
	}
	safego.Go("syntax scan", func(what string, r any, stack []byte) {
		finish()
		report(what, r, stack)
	}, func() {
		var t0 time.Time
		if durFn == nil {
			t0 = nowFn()
		}
		// A panic leaves err as set above and reaches finish through the
		// guard; the previous tokens stay.
		t, e := src.Scan(ctx, snap, prev)
		if e == nil && t != nil {
			if durFn != nil {
				took = durFn()
			} else {
				took = nowFn().Sub(t0)
			}
		}
		toks, err = t, e
		finish()
	})
}

// scheduleWake arms one retry-wake timer for st at st.retryAt, stopping any
// previous timer on st. The callback holds weak pointers only so a pending
// timer never pins the service or buffer. Called with s.mu held.
func (s *Service) scheduleWake(k weak.Pointer[buffer.Buffer], st *state) {
	if st.stopTimer != nil {
		st.stopTimer()
		st.stopTimer = nil
	}
	afterFn := s.after
	if afterFn == nil {
		report := s.onPanic // s.mu is held
		if report == nil {
			report = safego.Unowned
		}
		afterFn = func(d time.Duration, fn func()) func() {
			tm := time.AfterFunc(d, func() { // the timer's goroutine: guarded as safego.Go's are (R100)
				defer safego.Catch("syntax: retry wake", report)
				fn()
			})
			return func() { tm.Stop() }
		}
	}
	ws := weak.Make(s)
	retryAt := st.retryAt
	st.stopTimer = afterFn(st.pause, func() {
		if s := ws.Value(); s != nil {
			s.wakeRetry(k, st, retryAt)
		}
	})
}

func (s *Service) wakeRetry(k weak.Pointer[buffer.Buffer], st *state, retryAt time.Time) {
	s.mu.Lock()
	var wake func()
	if s.bufs[k] == st && !st.retryAt.IsZero() && st.retryAt.Equal(retryAt) {
		st.stopTimer = nil
		if st.note == notePaused {
			wake = s.wake
		}
	}
	s.mu.Unlock()
	if wake != nil {
		wake()
	}
}

func pausedNote(rem time.Duration) string {
	return notePaused + " · retry in " + shortDur(rem)
}

func shortDur(d time.Duration) string {
	secs := int((d + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	if secs < 60 {
		return fmt.Sprintf("%ds", secs)
	}
	if secs%60 == 0 {
		return fmt.Sprintf("%dm", secs/60)
	}
	return fmt.Sprintf("%dm%ds", secs/60, secs%60)
}

// Note says why the colours of b are off or limited, or "".
func (s *Service) Note(b *buffer.Buffer) string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.bufs[weak.Make(b)]
	if st == nil {
		return ""
	}
	if st.note == notePaused && !st.retryAt.IsZero() {
		if rem := st.retryAt.Sub(s.nowTime()); rem > 0 {
			return pausedNote(rem)
		}
		if st.running {
			return notePaused + " · retrying"
		}
		return notePaused + " · retry now"
	}
	return st.note
}

// Close drops all kept buffer states, cancelling running scans and stopping
// pending retry timers.
func (s *Service) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	var cleanups []runtime.Cleanup
	for k, st := range s.bufs {
		delete(s.bufs, k)
		if st.running {
			st.cancel()
		}
		if st.stopTimer != nil {
			st.stopTimer()
			st.stopTimer = nil
		}
		cleanups = append(cleanups, st.cleanup)
	}
	s.mu.Unlock()
	for _, cl := range cleanups {
		cl.Stop()
	}
}

// Forget drops what is kept for b and cancels its scan; a scan that ends
// after puts nothing back. The owner calls it when the last holder of b
// lets it go. A later Tokens of b starts again from nothing.
func (s *Service) Forget(b *buffer.Buffer) {
	if s == nil || b == nil {
		return
	}
	s.drop(weak.Make(b), true)
}

// freedKey is a cleanup's argument: weak pointers only. A cleanup's
// function and argument are roots while the buffer lives, so they must
// reach nothing that may reach the buffer: a method value of the Service
// would hold its wake and panic callbacks, which reach the owner, its
// documents and so the buffer, which would then never be freed (review
// of 823ffda9).
type freedKey struct {
	s weak.Pointer[Service]
	k weak.Pointer[buffer.Buffer]
}

// freed is Forget for a buffer the collector freed (its cleanup). A
// plain function, not a closure: it holds nothing.
func freed(f freedKey) {
	if s := f.s.Value(); s != nil {
		s.drop(f.k, false)
	}
}

// drop deletes k's state and cancels its scan. stop: also stop the
// state's cleanup (not from the cleanup itself).
func (s *Service) drop(k weak.Pointer[buffer.Buffer], stop bool) {
	s.mu.Lock()
	st := s.bufs[k]
	if st != nil {
		delete(s.bufs, k)
		if st.running {
			st.cancel() // context's cancel: no call out (R101)
		}
		if st.stopTimer != nil {
			st.stopTimer()
			st.stopTimer = nil
		}
	}
	s.mu.Unlock()
	if st != nil && stop {
		st.cleanup.Stop()
	}
}

// Len is the number of buffers whose state the service keeps.
func (s *Service) Len() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.bufs)
}

// Has reports whether the service keeps state for b.
func (s *Service) Has(b *buffer.Buffer) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bufs[weak.Make(b)] != nil
}

// Wait blocks until no scan of b is running (for tests).
func (s *Service) Wait(b *buffer.Buffer) {
	for {
		s.mu.Lock()
		st := s.bufs[weak.Make(b)]
		if st == nil || !st.running {
			s.mu.Unlock()
			return
		}
		done := st.done
		s.mu.Unlock()
		<-done
	}
}
