package syntax

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

func newBuf(s string) *buffer.Buffer { return buffer.New(rope.FromString(s), buffer.Options{}) }

func appendText(t *testing.T, b *buffer.Buffer, s string) {
	t.Helper()
	snap := b.Snapshot()
	n := snap.Text().Len()
	cs, err := change.New(n, change.Replace{Start: n, End: n, Text: s})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Apply(buffer.Tx{Actor: 1, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

type fnSource func(ctx context.Context, snap *buffer.Snapshot, prev Tokens) (Tokens, error)

func (fnSource) Handles(p string) bool { return strings.HasSuffix(p, ".x") }
func (f fnSource) Scan(ctx context.Context, s *buffer.Snapshot, p Tokens) (Tokens, error) {
	return f(ctx, s, p)
}

func whole(_ context.Context, s *buffer.Snapshot, _ Tokens) (Tokens, error) {
	return NewTokens(s.Rev(), []Span{{0, s.Text().Len(), Keyword}}, ""), nil
}

func TestSpansOrderedDisjointClipped(t *testing.T) {
	tk := NewTokens(3, []Span{{0, 4, Keyword}, {2, 5, String}, {6, 6, Number}, {6, 9, Comment}, {12, 20, Punct}}, "n")
	if tk.Rev() != 3 || tk.Note() != "n" {
		t.Fatal("rev or note")
	}
	for from := 0; from <= 21; from++ {
		for to := from; to <= 21; to++ {
			end := from
			tk.Spans(from, to, func(sp Span) {
				if sp.From < end || sp.To <= sp.From || sp.To > to {
					t.Fatalf("[%d,%d): bad span %+v after %d", from, to, sp, end)
				}
				end = sp.To
			})
		}
	}
	var got []Span
	tk.Spans(3, 14, func(sp Span) { got = append(got, sp) })
	want := []Span{{3, 4, Keyword}, {6, 9, Comment}, {12, 14, Punct}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

func TestTokensFollowHead(t *testing.T) {
	var wakes atomic.Int32
	s := NewService(fnSource(whole))
	s.SetWake(func() { wakes.Add(1) })
	b := newBuf("abc")
	if s.Tokens(b, "f.other") != nil {
		t.Fatal("unhandled path has tokens")
	}
	if s.Tokens(b, "f.x") != nil {
		t.Fatal("tokens before any scan")
	}
	s.Wait(b)
	tk := s.Tokens(b, "f.x")
	if tk == nil || tk.Rev() != b.Snapshot().Rev() || wakes.Load() != 1 {
		t.Fatalf("tokens %v wakes %d", tk, wakes.Load())
	}
	appendText(t, b, "def")
	if old := s.Tokens(b, "f.x"); old != tk {
		t.Fatal("stale tokens not returned while scanning")
	}
	s.Wait(b)
	if tk = s.Tokens(b, "f.x"); tk.Rev() != b.Snapshot().Rev() {
		t.Fatal("not rescanned")
	}
	s.Forget(b)
	if s.Tokens(b, "f.x") != nil {
		t.Fatal("kept after Forget")
	}
	s.Wait(b)
}

// I24: a source that blocks never blocks Tokens, and a newer revision
// cancels it.
func TestBlockingSourceAndCancel(t *testing.T) {
	loadbudget.Watch(t)
	var started, cancelled atomic.Int32
	block := atomic.Bool{}
	block.Store(true)
	s := NewService(fnSource(func(ctx context.Context, snap *buffer.Snapshot, p Tokens) (Tokens, error) {
		started.Add(1)
		if block.Load() {
			<-ctx.Done()
			cancelled.Add(1)
			return nil, ctx.Err()
		}
		return whole(ctx, snap, p)
	}))
	b := newBuf("abc")
	t0 := time.Now()
	for range 100 {
		if s.Tokens(b, "f.x") != nil {
			t.Fatal("tokens from a blocked scan")
		}
	}
	if d := time.Since(t0); d > loadbudget.Budget(time.Second) {
		t.Fatalf("Tokens blocked for %v", d)
	}
	if started.Load() > 1 {
		t.Fatalf("%d scans of one buffer at once", started.Load())
	}
	// the scan runs on its own goroutine: it must be inside the source
	// before the test stops blocking, or it would never be cancelled
	for dl := time.Now().Add(10 * time.Second); started.Load() == 0 && time.Now().Before(dl); {
		time.Sleep(time.Millisecond)
	}
	block.Store(false)
	appendText(t, b, "x") // a newer revision: the running scan is cancelled
	s.Tokens(b, "f.x")
	s.Wait(b)
	if cancelled.Load() != 1 {
		t.Fatalf("cancelled %d", cancelled.Load())
	}
	if n := s.Note(b); n != "" {
		t.Fatalf("a cancelled scan left the note %q", n)
	}
	s.Tokens(b, "f.x")
	s.Wait(b)
	if tk := s.Tokens(b, "f.x"); tk == nil || tk.Rev() != b.Snapshot().Rev() {
		t.Fatal("no scan of the head after the cancel")
	}
}

func TestPanicAndErrorKeepOldTokens(t *testing.T) {
	var mode atomic.Int32
	s := NewService(fnSource(func(ctx context.Context, snap *buffer.Snapshot, p Tokens) (Tokens, error) {
		switch mode.Load() {
		case 1:
			panic("boom")
		case 2:
			return nil, errors.New("bad")
		}
		return whole(ctx, snap, p)
	}))
	b := newBuf("abc")
	s.Tokens(b, "f.x")
	s.Wait(b)
	good := s.Tokens(b, "f.x")
	if good == nil {
		t.Fatal("no tokens")
	}
	for m := int32(1); m <= 2; m++ {
		mode.Store(m)
		appendText(t, b, "y")
		s.Tokens(b, "f.x")
		s.Wait(b)
		mode.Store(3) // whatever starts next succeeds; look before it does
		s.mu.Lock()
		st := s.bufs[weak.Make(b)]
		tk, note := st.tokens, st.note
		s.mu.Unlock()
		if tk != good || note == "" {
			t.Fatalf("mode %d: tokens %v note %q", m, tk, note)
		}
		s.Tokens(b, "f.x")
		s.Wait(b)
		if good = s.Tokens(b, "f.x"); good.Rev() != b.Snapshot().Rev() || s.Note(b) != "" {
			t.Fatalf("mode %d: no recovery", m)
		}
	}
}

func TestSizeLimit(t *testing.T) {
	defer func(n int) { MaxBytes = n }(MaxBytes)
	MaxBytes = 8
	var scans atomic.Int32
	s := NewService(fnSource(func(ctx context.Context, snap *buffer.Snapshot, p Tokens) (Tokens, error) {
		scans.Add(1)
		return whole(ctx, snap, p)
	}))
	b := newBuf("0123456789")
	if s.Tokens(b, "f.x") != nil || scans.Load() != 0 || !strings.Contains(s.Note(b), "over 8 bytes") {
		t.Fatalf("scans %d note %q", scans.Load(), s.Note(b))
	}
}

func TestSlowTwiceTurnsOff(t *testing.T) {
	defer func(d time.Duration) { SlowScan = d }(SlowScan)
	SlowScan = time.Millisecond
	var scans atomic.Int32
	s := NewService(fnSource(func(ctx context.Context, snap *buffer.Snapshot, p Tokens) (Tokens, error) {
		scans.Add(1)
		time.Sleep(5 * time.Millisecond)
		return whole(ctx, snap, p)
	}))
	b := newBuf("abc")
	s.Tokens(b, "f.x")
	s.Wait(b)
	if s.Tokens(b, "f.x") == nil {
		t.Fatal("off after one slow scan")
	}
	appendText(t, b, "z")
	s.Tokens(b, "f.x")
	s.Wait(b)
	appendText(t, b, "z")
	if s.Tokens(b, "f.x") != nil || !strings.Contains(s.Note(b), "colours paused") {
		t.Fatalf("not off: note %q", s.Note(b))
	}
	s.Wait(b)
	if scans.Load() != 2 {
		t.Fatalf("%d scans", scans.Load())
	}
}

func TestConcurrentUse(t *testing.T) {
	s := NewService(fnSource(whole))
	b := newBuf("abc")
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 200 {
			s.Tokens(b, "f.x")
			s.Note(b)
		}
	}()
	for range 50 {
		appendText(t, b, "q")
		s.Tokens(b, "f.x")
	}
	<-done
	s.Wait(b)
}

// A buffer that becomes unreachable without a Forget (a holder that never
// called it, or a Tokens of a buffer already forgotten) is not kept: the
// service holds it weakly and drops its state once it is freed.
func TestUnreachableBufferIsDropped(t *testing.T) {
	s := NewService(okSource{})
	for range 100 {
		b := buffer.New(rope.FromString("package x\n"), buffer.Options{})
		s.Tokens(b, "f.go")
		s.Wait(b)
	}
	b := buffer.New(rope.FromString("package y\n"), buffer.Options{})
	s.Tokens(b, "f.go")
	s.Wait(b)
	for end := time.Now().Add(10 * time.Second); s.Len() > 1; {
		if time.Now().After(end) {
			t.Fatalf("%d buffers kept after their buffers were freed; want 1 (the one still held)", s.Len())
		}
		runtime.GC()
		time.Sleep(time.Millisecond)
	}
	if !s.Has(b) || s.Tokens(b, "f.go") == nil {
		t.Fatal("a buffer still held lost its state")
	}
	// Forget stops the cleanup: forgetting and asking again many times
	// keeps one state, and the buffer freed at last leaves none.
	for range 100 {
		s.Forget(b)
		s.Tokens(b, "f.go")
		s.Wait(b)
	}
	if s.Len() != 1 {
		t.Fatalf("%d states for one buffer", s.Len())
	}
	runtime.KeepAlive(b)
	b = nil
	for end := time.Now().Add(10 * time.Second); s.Len() > 0; {
		if time.Now().After(end) {
			t.Fatalf("%d kept after the last buffer was freed", s.Len())
		}
		runtime.GC()
		time.Sleep(time.Millisecond)
	}
}

type okSource struct{}

func (okSource) Handles(path string) bool { return strings.HasSuffix(path, ".go") }
func (okSource) Scan(_ context.Context, snap *buffer.Snapshot, _ Tokens) (Tokens, error) {
	return NewTokens(snap.Rev(), []Span{{From: 0, To: 1, Class: Keyword}}, ""), nil
}
