package lookupwire

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/wire"
)

type gwr3SeqService struct {
	mu    sync.Mutex
	calls []lookup.Request
	fn    func(idx int, ctx context.Context, r lookup.Request) (*lookup.Result, error)
}

func (s *gwr3SeqService) Lookup(ctx context.Context, r lookup.Request) (*lookup.Result, error) {
	s.mu.Lock()
	idx := len(s.calls)
	s.calls = append(s.calls, r)
	s.mu.Unlock()
	return s.fn(idx, ctx, r)
}

// Late answer after timeout must be dropped and never land in a later lookup's slot.
func TestZZGWR3LateAnswerDroppedNeverLandsInLaterLookup(t *testing.T) {
	entered1 := make(chan struct{})
	release1 := make(chan struct{})
	done1 := make(chan struct{})
	svc := &gwr3SeqService{
		fn: func(idx int, _ context.Context, _ lookup.Request) (*lookup.Result, error) {
			if idx == 0 {
				close(entered1)
				<-release1 // deliberately ignores ctx
				defer close(done1)
				return &lookup.Result{
					Layer: index.LayerLanguageServer,
					Hits:  []lookup.Hit{h("b.go", 10, index.GroupCode)},
				}, nil
			}
			time.Sleep(15 * time.Millisecond)
			return &lookup.Result{
				Layer: index.LayerLanguageServer,
				Hits:  []lookup.Hit{h("c.go", 20, index.GroupCode)},
			}, nil
		},
	}
	l := New(svc, nil)

	res1, err := l.Def(context.Background(), wire.SymbolRequest{Name: "Foo", BudgetMS: 25})
	if err != nil {
		t.Fatal(err)
	}
	if !res1.TimedOut || !strings.HasPrefix(res1.Fallback, lookup.NoteNotReady) {
		t.Fatalf("first lookup: got %+v, want TimedOut/NoteNotReady", res1)
	}
	<-entered1

	// Start second lookup, and release the first lookup's late answer right as it runs.
	type out struct {
		res wire.LookupResult
		err error
	}
	ch2 := make(chan out, 1)
	go func() {
		v, err := l.Def(context.Background(), wire.SymbolRequest{Name: "Bar", BudgetMS: 500})
		ch2 <- out{v, err}
	}()
	time.Sleep(5 * time.Millisecond)
	close(release1)
	<-done1

	o2 := <-ch2
	if o2.err != nil {
		t.Fatal(o2.err)
	}
	if o2.res.TimedOut || len(o2.res.Groups[0].Hits) != 1 || o2.res.Groups[0].Hits[0].Path != "c.go" {
		t.Fatalf("second lookup got stale or wrong answer: %+v", o2.res)
	}
}

// Two lookups in a row against a hung gopls: the second still times out at its
// own budget from its own request (not instantly, and not carrying the first's deadline).
func TestZZGWR3TwoLookupsInARowAgainstHungGopls(t *testing.T) {
	unblock := make(chan struct{})
	defer close(unblock)
	svc := &gwr3SeqService{
		fn: func(_ int, ctx context.Context, _ lookup.Request) (*lookup.Result, error) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-unblock:
				return &lookup.Result{}, nil
			}
		},
	}
	l := New(svc, nil)

	for i := range 2 {
		start := time.Now()
		res, err := l.Def(context.Background(), wire.SymbolRequest{Name: "Hung", BudgetMS: 60})
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("lookup %d err: %v", i, err)
		}
		if !res.TimedOut || !strings.HasPrefix(res.Fallback, lookup.NoteNotReady) {
			t.Fatalf("lookup %d: got %+v, want TimedOut", i, res)
		}
		if elapsed < 45*time.Millisecond || elapsed > 500*time.Millisecond {
			t.Fatalf("lookup %d elapsed %v, want ~60ms from its own request", i, elapsed)
		}
	}

	// Default budget (BudgetMS 0 and DefAt) passes wire.DefaultBudget (30s) on consecutive requests.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := l.Def(ctx, wire.SymbolRequest{Name: "A"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("def with cancelled ctx: %v", err)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel2()
	if _, err := l.DefAt(ctx2, "a.go", 1, 2, "A"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("defAt with cancelled ctx: %v", err)
	}
	svc.mu.Lock()
	defer svc.mu.Unlock()
	for i := 2; i <= 3; i++ {
		if svc.calls[i].Budget != wire.DefaultBudget {
			t.Fatalf("call %d Budget = %v, want %v", i, svc.calls[i].Budget, wire.DefaultBudget)
		}
	}
}

// Budget expiring right around answer arrival, and ctx cancel during a blocked feed.
func TestZZGWR3BudgetEdgeAndFeedCancel(t *testing.T) {
	// 1. Answer arriving just before timer vs after timer: clean result, never error/panic.
	svc := &gwr3SeqService{
		fn: func(_ int, _ context.Context, _ lookup.Request) (*lookup.Result, error) {
			time.Sleep(20 * time.Millisecond)
			return &lookup.Result{Layer: index.LayerLanguageServer, Hits: []lookup.Hit{h("b.go", 1, index.GroupCode)}}, nil
		},
	}
	l := New(svc, nil)
	res, err := l.Def(context.Background(), wire.SymbolRequest{Name: "Edge", BudgetMS: 20})
	if err != nil {
		t.Fatal(err)
	}
	if !res.TimedOut && (res.Layer != wire.LayerGopls || len(res.Groups[0].Hits) != 1) {
		t.Fatalf("edge lookup returned half-state: %+v", res)
	}

	// 2. Caller ctx cancel returns immediately even when feed ignores ctx.
	unblockFeed := make(chan struct{})
	defer close(unblockFeed)
	l2 := New(&fakeService{res: &lookup.Result{}}, func() (map[string]int64, []string) {
		<-unblockFeed
		return nil, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = l2.DefAt(ctx, "a.go", 1, 1, "X")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ctx cancel during blocked feed: got %v, want DeadlineExceeded", err)
	}
	if time.Since(start) > 250*time.Millisecond {
		t.Fatalf("ctx cancel waited for blocked feed (%v)", time.Since(start))
	}
}

// Attack: when feed() blocks (e.g. feed.update -> h.Open -> fr.open blocked on
// f.mu held by a hung gopls in fr.feed), N timed-out symbol lookups hold
// FedTracker.mu and pile up N abandoned goroutines without limit, AND block
// Search (which shares FedTracker and has no timeout).
func TestZZGWR3HungFeedLeaksGoroutinesAndBlocksSearch(t *testing.T) {
	t.Skip("known open, as on editor before this change (manager, 2026-12-01): a gopls hung in feed holds one goroutine per lookup and blocks Search until it exits; on editor the lookup itself never returned")
	unblock := make(chan struct{})
	defer close(unblock)

	l := NewFed(&gwr3SeqService{fn: func(_ int, _ context.Context, _ lookup.Request) (*lookup.Result, error) {
		return &lookup.Result{Layer: index.LayerIndex}, nil
	}}, func() (map[string]int64, uint64, []string) {
		<-unblock
		return nil, 1, nil
	})

	runtime.GC()
	base := runtime.NumGoroutine()

	const n = 6
	for i := range n {
		res, err := l.Def(context.Background(), wire.SymbolRequest{Name: "Foo", BudgetMS: 15})
		if err != nil {
			t.Fatalf("lookup %d err: %v", i, err)
		}
		if !res.TimedOut {
			t.Fatalf("lookup %d: want TimedOut, got %+v", i, res)
		}
	}

	after := runtime.NumGoroutine()
	if leaked := after - base; leaked >= n {
		t.Errorf("N=%d timed-out lookups piled up %d goroutines (base=%d after=%d)", n, leaked, base, after)
	}

	// Search must not deadlock behind an abandoned lookup's FedTracker.Feed lock.
	searchDone := make(chan error, 1)
	go func() {
		_, err := l.Search(context.Background(), wire.SearchRequest{Pattern: "Foo"})
		searchDone <- err
	}()
	select {
	case err := <-searchDone:
		if err != nil {
			t.Fatalf("Search err: %v", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Errorf("Search blocked indefinitely behind abandoned lookup holding FedTracker.mu")
	}
}
