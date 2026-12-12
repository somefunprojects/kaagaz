package ui

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/gitlist"
)

// TestZZBlameRest1ReviewAddTabCancelsUnrelatedFreshJob: addTab(kindReview)
// stamps blameOpen on every tab in w.tabs rather than only files held by the
// review (and runs on move/carry too). When a fresh HEAD check is already in
// flight for an open file tab unrelated to Review, opening the Review tab
// cancels that fresh job and triggers a duplicate HEAD check.
func TestZZBlameRest1ReviewAddTabCancelsUnrelatedFreshJob(t *testing.T) {
	v1 := "package p\n\nfunc a() {}\nfunc b() {}\n"
	h1 := "1111111111111111111111111111111111111111"
	b1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

	var callNum atomic.Int32
	started1 := make(chan struct{})
	release1 := make(chan struct{})
	var once sync.Once
	unlock := func() { once.Do(func() { close(release1) }) }
	t.Cleanup(unlock)
	var cancelled1 atomic.Bool

	ms := newMemStore(map[string]string{"/remote/ws/a.go": v1})
	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
	w, h, frameAt := openBlameWS(t, Config{
		Root:   "/remote/ws",
		Remote: true,
		Layout: LayoutFile,
		Store:  ms,
		Blame: func(ctx context.Context, path string, _ int64, wantText bool, prevHead, prevBlob string) (*gitlist.Blame, error) {
			n := callNum.Add(1)
			if n == 1 {
				close(started1)
				select {
				case <-ctx.Done():
					cancelled1.Store(true)
					return nil, ctx.Err()
				case <-release1:
				}
			}
			return boheadBlame(h1, b1, "Alice", "commit-1", []uint32{1, 1, 1, 1}, v1), nil
		},
	}, "a.go")
	frameAt(now)
	if v := w.reviewTab(); v != nil {
		w.closeReview(h, w.whereIs(v), v)
		frameAt(now)
	}

	ed := w.FileEditor()
	ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	frameAt(now) // starts fresh job #1 for a.go
	select {
	case <-started1:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: fresh job #1 never started")
	}

	// Open Review tab while a.go (not in any review) has a fresh HEAD check in flight.
	w.reviewTabOpen()
	frameAt(now)
	unlock()
	waitBlame(t, w, now, frameAt)

	if cancelled1.Load() || callNum.Load() != 1 {
		t.Errorf("opening Review tab cancelled unrelated fresh HEAD check: cancelled1=%v calls=%d, want false / 1",
			cancelled1.Load(), callNum.Load())
	}
}
