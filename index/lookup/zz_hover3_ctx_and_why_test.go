package lookup

// Review findings (hover plumbing r3, index/lookup, SMALL):
//  1. service.LookupHover cuts err.Error() at the first filepath.Separator
//     without a fallback when the prefix is empty (an error starting with
//     "/"), returning ("", "", nil) — silent with no reason (P1).
//  2. service.LookupHover checks r.Pos == nil before ctx.Err(), so an
//     already-cancelled ctx with r.Pos == nil returns ErrBadRequest instead
//     of ctx.Err() (unlike service.Lookup and the "// the context's first"
//     intent).

import (
	"context"
	"errors"
	"testing"
)

func TestZZHover3LeadingSlashErrorProducesEmptyWhy(t *testing.T) {
	_, ws := newHoverTestRepo(t)
	snap, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	svc := New(ws, errHoverer{err: errors.New("/Users/alice/repo/a.go: permission denied")}).(Hovers)

	text, why, err := svc.LookupHover(context.Background(), Request{Pos: &Pos{Path: "a.go", Line: 3, Col: 6}, Seen: snap.Files["a.go"]})
	if err != nil || text != "" {
		t.Fatalf("unexpected text=%q err=%v", text, err)
	}
	if why == "" || why == "not the text shown" || why == "changed since walked" {
		t.Fatalf("SMALL (empty why): LookupHover returned why=%q on leading-separator error; want non-empty error reason", why)
	}
}

func TestZZHover3CancelledCtxWithNilPosReturnsCanceled(t *testing.T) {
	_, ws := newHoverTestRepo(t)
	svc := New(ws, errHoverer{}).(Hovers)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, why, err := svc.LookupHover(ctx, Request{Pos: nil})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("SMALL (cancel order): LookupHover(cancelled, Pos: nil) returned why=%q err=%v; want context.Canceled", why, err)
	}
}
