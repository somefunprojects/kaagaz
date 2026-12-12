package main

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
)

type hyd2StreamEd struct {
	wire.Editor
	pages     int
	later     int
	changeAt  int32
	delay     time.Duration
	asked     atomic.Int32
	mu        sync.Mutex
	seenAtAsk []string
}

func (e *hyd2StreamEd) Show(ctx context.Context, r wire.ShowRequest) (wire.ViewInfo, error) {
	if e.delay > 0 {
		select {
		case <-time.After(e.delay):
		case <-ctx.Done():
			return wire.ViewInfo{}, ctx.Err()
		}
	}
	n := e.asked.Add(1)
	pages := e.pages
	ver := "00000000000000aa"
	prefix := "v1"
	if e.changeAt > 0 && n > e.changeAt {
		pages = e.later
		ver = "00000000000000bb"
		prefix = "v2"
	}
	if err := wire.CheckVersion(r.Version, ver); err != nil {
		return wire.ViewInfo{}, err
	}
	page := max(r.Page, 1)
	if page > pages {
		return wire.ViewInfo{}, wire.PageOutOfRange(page, pages, ver)
	}
	return wire.ViewInfo{
		Kind:    wire.ShowReview,
		Text:    fmt.Sprintf("%s page %d\n", prefix, page),
		Page:    page,
		Pages:   pages,
		Version: ver,
	}, nil
}

// TestHyd2KgzReviewTextAllExact64And65Pages tests the exact wire.MaxAllPages
// (64) boundary, per-page wait exceeding 1x page wait across 64 pages, and the
// 65-page refusal right after page 1.
func TestHyd2KgzReviewTextAllExact64And65Pages(t *testing.T) {
	oldWait := reviewTextPageWait
	reviewTextPageWait = 80 * time.Millisecond
	t.Cleanup(func() { reviewTextPageWait = oldWait })

	// Exactly 64 pages, 20 ms per page = ~1.28 s total >> 80 ms per-page wait.
	ed64 := &hyd2StreamEd{pages: wire.MaxAllPages, delay: 20 * time.Millisecond}
	c64 := pagedClient(t, ed64)
	var out64, err64 bytes.Buffer
	if err := reviewText(context.Background(), c64, clientEnv{stdout: &out64, stderr: &err64}, wire.Origin{}, reviewTextOpts{all: true}); err != nil {
		t.Fatalf("64 pages failed: %v", err)
	}
	if err64.Len() != 0 {
		t.Fatalf("unexpected stderr for --all: %q", err64.String())
	}
	var want64 strings.Builder
	for p := 1; p <= wire.MaxAllPages; p++ {
		fmt.Fprintf(&want64, "v1 page %d\n", p)
	}
	if out64.String() != want64.String() {
		t.Fatalf("64 pages output mismatch (got %d bytes, want %d)", out64.Len(), want64.Len())
	}

	// Exactly 65 pages: refused right after page 1, nothing printed, names 65 pages and --page/--version.
	ed65 := &hyd2StreamEd{pages: wire.MaxAllPages + 1}
	c65 := pagedClient(t, ed65)
	var out65, err65 bytes.Buffer
	err := reviewText(context.Background(), c65, clientEnv{stdout: &out65, stderr: &err65}, wire.Origin{}, reviewTextOpts{all: true})
	if err == nil {
		t.Fatal("65 pages unexpectedly succeeded")
	}
	if out65.Len() != 0 {
		t.Fatalf("65 pages printed to stdout before refusal: %q", out65.String())
	}
	if got := ed65.asked.Load(); got != 1 {
		t.Fatalf("65 pages asked %d times, want 1", got)
	}
	msg := err.Error()
	if !strings.Contains(msg, fmt.Sprintf("%d pages", wire.MaxAllPages+1)) ||
		!strings.Contains(msg, "--page N --version 00000000000000aa") {
		t.Fatalf("65 pages refusal missing count or page command: %q", msg)
	}
}

// TestHyd2KgzReviewTextAllChangeMidStreamConcurrentAndCancel tests mid-stream
// change (including shrinking to 1 page), two concurrent --all callers on the
// same version, and cancellation mid-stream with goroutine baseline check.
func TestHyd2KgzReviewTextAllChangeMidStreamConcurrentAndCancel(t *testing.T) {
	// 1. Review changes after page 3 to a 1-page review: stops with "ask again", never prints v2.
	edChange := &hyd2StreamEd{pages: 6, later: 1, changeAt: 3}
	cChange := pagedClient(t, edChange)
	var outChg, errChg bytes.Buffer
	err := reviewText(context.Background(), cChange, clientEnv{stdout: &outChg, stderr: &errChg}, wire.Origin{}, reviewTextOpts{all: true})
	if err == nil || !strings.Contains(err.Error(), "ask again") {
		t.Fatalf("mid-stream change err = %v, want \"ask again\"", err)
	}
	if outChg.String() != "v1 page 1\nv1 page 2\nv1 page 3\n" || strings.Contains(outChg.String(), "v2") {
		t.Fatalf("mid-stream change printed wrong bytes: %q", outChg.String())
	}

	// 2. Two concurrent --all callers on the same version.
	edTwo := &hyd2StreamEd{pages: 10, delay: 5 * time.Millisecond}
	c1 := pagedClient(t, edTwo)
	c2 := pagedClient(t, edTwo)
	var wg sync.WaitGroup
	outs := make([]string, 2)
	errs := make([]error, 2)
	for i, cl := range []*wire.Client{c1, c2} {
		wg.Add(1)
		go func(idx int, c *wire.Client) {
			defer wg.Done()
			var b, eb bytes.Buffer
			errs[idx] = reviewText(context.Background(), c, clientEnv{stdout: &b, stderr: &eb}, wire.Origin{}, reviewTextOpts{all: true})
			outs[idx] = b.String()
		}(i, cl)
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || outs[0] != outs[1] || !strings.Contains(outs[0], "v1 page 10\n") {
		t.Fatalf("two concurrent --all callers failed: errs=%v lens=(%d,%d)", errs, len(outs[0]), len(outs[1]))
	}

	// 3. Cancel mid-stream after page 2, verify goroutines return to baseline.
	runtime.GC()
	baseline := runtime.NumGoroutine()

	edSlow := &hyd2StreamEd{pages: 10, delay: 40 * time.Millisecond}
	cCancel := pagedClient(t, edSlow)
	ctx, cancel := context.WithCancel(context.Background())
	var outCancel, errCancel bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- reviewText(ctx, cCancel, clientEnv{stdout: &outCancel, stderr: &errCancel}, wire.Origin{}, reviewTextOpts{all: true})
	}()
	deadline := time.Now().Add(5 * time.Second)
	for edSlow.asked.Load() < 3 {
		if time.Now().After(deadline) {
			t.Fatal("never reached page 3")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("cancelled --all unexpectedly succeeded")
	}
	cCancel.Close()

	gDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(gDeadline) {
		if runtime.NumGoroutine() <= baseline {
			return
		}
		runtime.Gosched()
		time.Sleep(5 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > baseline+1 {
		t.Fatalf("goroutines leaked after cancel/Close: baseline=%d after=%d", baseline, after)
	}
}
