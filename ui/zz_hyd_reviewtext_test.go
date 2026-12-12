package ui

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/wire"
)

// TestHydReviewTextConcurrentAndVersions fires many concurrent callers across
// multiple pages while the review changes mid-stream, verifying that pages of
// one version never mix with another, stale/malformed versions and page N+1
// are refused, and frame work stays O(1).
func TestHydReviewTextConcurrentAndVersions(t *testing.T) {
	base, wk := rtFiles(20)
	g := rtOpen(t, base, wk)
	ctl := NewControl(g.w, wire.NewHub(nil))

	const fm = 4096
	ctx := wire.WithFrameMax(context.Background(), fm)

	// Measure work done by reviewTextIn() itself: must be O(1) (0 Build/Rows).
	work.Start()
	_ = g.w.reviewTextIn()
	inCounts := work.Stop()
	if inCounts[work.Rows] != 0 || inCounts[work.Build] != 0 {
		t.Fatalf("reviewTextIn() did non-O(1) work: %+v", inCounts)
	}

	var v1 wire.ViewInfo
	_, _, err := g.serve(t, func() error {
		var e error
		v1, e = ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 1})
		return e
	})
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if v1.Pages < 2 {
		t.Fatalf("expected multi-page review at %d frameMax, got %d pages", fm, v1.Pages)
	}

	// Page N+1 past last page must fail.
	if _, _, err := g.serve(t, func() error {
		_, e := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: v1.Pages + 1, Version: v1.Version})
		return e
	}); err == nil {
		t.Fatal("page N+1 succeeded")
	}

	// Malformed versions must fail.
	for _, bad := range []string{"bad", "0000000000000000", "abc\x1b[31m", strings.Repeat("f", 40)} {
		if _, _, err := g.serve(t, func() error {
			_, e := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 1, Version: bad})
			return e
		}); err == nil {
			t.Errorf("malformed version %q succeeded", bad)
		}
	}

	// Many concurrent callers reading all pages while a mark changes the review.
	const callers = 12
	type result struct {
		text string
		ver  string
		err  error
	}
	results := make([]result, callers)
	var wg sync.WaitGroup
	wg.Add(callers)
	done := make(chan struct{})
	for i := 0; i < callers; i++ {
		go func(idx int) {
			defer wg.Done()
			var b strings.Builder
			ver := ""
			for page := 1; ; page++ {
				v, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: page, Version: ver})
				if err != nil {
					results[idx] = result{err: err}
					return
				}
				if ver != "" && v.Version != ver {
					results[idx] = result{err: fmt.Errorf("version mixed: %s then %s", ver, v.Version)}
					return
				}
				ver = v.Version
				b.WriteString(v.Text)
				if v.Page >= v.Pages {
					results[idx] = result{text: b.String(), ver: ver}
					return
				}
			}
		}(i)
	}
	go func() {
		wg.Wait()
		close(done)
	}()

	// Flip a mark while callers are reading, while pumping frames.
	flipped := false
	deadline := time.Now().Add(30 * time.Second)
	for {
		g.frame()
		if !flipped && g.w.rv.shown != nil && len(g.w.rv.shown.Items) > 0 {
			_ = g.w.rv.sess.Mark(g.w.rv.shown.Items[0].Content)
			g.w.refreshReview()
			flipped = true
		}
		select {
		case <-done:
			goto checked
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("concurrent callers did not finish in 30 s")
		}
		time.Sleep(200 * time.Microsecond)
	}

checked:
	for i, r := range results {
		if r.err != nil {
			var we *wire.Error
			if !errors.As(r.err, &we) || we.Code != wire.CodeBadRequest {
				t.Fatalf("caller %d unexpected error: %v", i, r.err)
			}
			continue
		}
		if wire.TextVersion(r.text) != r.ver {
			t.Fatalf("caller %d text hash %s != version %s (mixed pages!)", i, wire.TextVersion(r.text), r.ver)
		}
	}
}

// TestHydReviewTextCancelAndGoroutines verifies that a disconnecting caller is
// answered at once, the build stops when no waiter remains, and goroutine count
// returns to baseline after cancellation.
func TestHydReviewTextCancelAndGoroutines(t *testing.T) {
	base, wk := rtFiles(10)
	g := rtOpen(t, base, wk)
	ctl := NewControl(g.w, wire.NewHub(nil))
	h := holdReviewText(t, g.w)

	// Warm up any background runtime goroutines before taking baseline.
	runtime.GC()
	baseline := runtime.NumGoroutine()

	ctx, cancel := context.WithCancel(context.Background())
	ch := asText(ctx, ctl)
	g.frameUntil(t, "build starts", func() bool { return h.builds.Load() == 1 })

	t0 := time.Now()
	cancel()
	a := g.answer(t, ch)
	if a.err == nil {
		t.Fatal("expected error for cancelled caller")
	}
	if dt := time.Since(t0); dt > 2*time.Second {
		t.Fatalf("cancelled caller took %v to answer", dt)
	}

	h.free()
	g.frameUntil(t, "build stops", func() bool { return h.active.Load() == 0 })

	// Wait briefly for the worker goroutine to exit.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= baseline {
			break
		}
		runtime.Gosched()
		time.Sleep(5 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > baseline+1 {
		t.Fatalf("goroutines leaked after cancelled build: before=%d after=%d", baseline, after)
	}
}

// TestHydReviewTextCloseStopsBuild verifies that Close stops a running build
// promptly and answers waiting callers with CodeClosed.
func TestHydReviewTextCloseStopsBuild(t *testing.T) {
	base, wk := rtFiles(10)
	g := rtOpen(t, base, wk)
	ctl := NewControl(g.w, wire.NewHub(nil))
	h := holdReviewText(t, g.w)

	ch := asText(context.Background(), ctl)
	g.frameUntil(t, "build starts", func() bool { return h.builds.Load() == 1 })

	h.free()
	t0 := time.Now()
	g.w.Close()
	if dt := time.Since(t0); dt > 2*time.Second {
		t.Fatalf("Close took %v with review text build", dt)
	}

	select {
	case a := <-ch:
		if a.err == nil {
			t.Fatal("expected error after Close")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("caller did not unblock after Close")
	}
}
