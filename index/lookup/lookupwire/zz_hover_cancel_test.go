package lookupwire

// Review finding (cancellation / hang in HoverAt):
// Unlike lookup and AtFast (which run l.fed + service call inside l.timed),
// HoverAt calls l.fed synchronously without checking ctx.Err() and without
// l.timed. When l.feed blocks (e.g. h.Open waiting on f.mu while a worktree
// loads or a hung gopls blocks stdin), cancelling ctx on pointer move does
// not unblock HoverAt, and an already-cancelled ctx still runs l.fed.

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

type stubHoverSvc struct{}

func (stubHoverSvc) Lookup(context.Context, lookup.Request) (*lookup.Result, error) {
	return &lookup.Result{}, nil
}

func (stubHoverSvc) LookupHover(ctx context.Context, _ lookup.Request) (string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	return "func F()", "", nil
}

func TestZZHoverAtRespectsCtxDuringBlockedFeed(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	defer close(release)

	l := NewFed(stubHoverSvc{}, func() (map[string]int64, uint64, []string) {
		close(entered)
		<-release
		return nil, 1, nil
	}).(Hover)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, _, err := l.HoverAt(ctx, "a.go", 1, 1, [32]byte{1})
		done <- err
	}()
	<-entered
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("HoverAt returned %v after cancel, want context.Canceled", err)
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatalf("BIG (cancel/hang): HoverAt blocked in l.fed ignoring ctx cancellation (unlike DefAt/AtFast which use l.timed)")
	}
}

func TestZZHoverAtAlreadyCancelledStillRunsFeed(t *testing.T) {
	var feeds atomic.Int32
	l := NewFed(stubHoverSvc{}, func() (map[string]int64, uint64, []string) {
		feeds.Add(1)
		return nil, 1, nil
	}).(Hover)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := l.HoverAt(ctx, "a.go", 1, 1, [32]byte{1})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("HoverAt(cancelled): err=%v, want context.Canceled", err)
	}
	if n := feeds.Load(); n != 0 {
		t.Fatalf("SMALL (cancel): HoverAt ran l.fed %d times on an already-cancelled ctx; want 0", n)
	}
}
