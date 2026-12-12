package server

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
)

// TestZZXfamR3RenameNoOverlaysRefusedCloseAndStaleOverlay: handleLookupRename
// skips tracker.Feed(feed) whenever HasOverlays is false (e.g. after a failed
// SetLookupMode("off") or with no unsaved source), regressing editor's
// behaviour and breaking parity with Search/Def/Refs/At:
//   - refused_close_is_said: when gopls refused to close a previously fed
//     buffer ("still open in gopls"), Rename with HasOverlays=false neither
//     retries closing it nor reports the refused close.
//   - closes_previously_fed_overlay: a previously fed unsaved overlay stays
//     open in gopls across Rename with HasOverlays=false, so h.Rename runs
//     against stale unsaved text instead of disk and can surface a false gopls
//     error (such as ErrNoIdent) from that stale text.
func TestZZXfamR3RenameNoOverlaysRefusedCloseAndStaleOverlay(t *testing.T) {
	zzNoGopls(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	t.Run("refused_close_is_said", func(t *testing.T) {
		repo := zzFeedRepo(t, []string{"fa"})
		s := zzFeedServer(t, repo, &zzFeedOpener{})
		o := &zzRefuseCloseOpener{}
		s.lkMu.Lock()
		s.lkFeed.ov = o
		s.lkMu.Unlock()

		// Feed fa.go so gopls holds it; next request with HasOverlays=false
		// must try to close it and report the refused close.
		zzSearchRaw(t, ctx, s, "Foofa", zzOverlay("fa", 3, "package zzfeed\n\n// unsaved\nfunc Foofa() {}\n"), true, 0)

		_, before := o.counts()
		_, err := zzCall(ctx, s, remote.OpLookupRename, remote.LookupRenameReq{
			Path:        "fa.go",
			Line:        3,
			Col:         6,
			NewName:     "Bar",
			HasOverlays: false,
		})
		if err == nil {
			t.Fatal("Rename with HasOverlays=false and refused close unexpectedly succeeded")
		}
		_, after := o.counts()
		if after == before {
			t.Errorf("Rename with HasOverlays=false did not attempt to close previously fed fa.go (closes=%d)", after)
		}
		msg := err.Error()
		if !strings.Contains(msg, "could not be cleared from gopls") && !strings.Contains(msg, "still open in gopls") {
			t.Errorf("Rename with HasOverlays=false and refused close err = %q; want refused-close error", msg)
		}
	})

	t.Run("closes_previously_fed_overlay", func(t *testing.T) {
		repo := zzFeedRepo(t, []string{"fa"})
		o := &zzFeedOpener{}
		s := zzFeedServer(t, repo, o)

		// Feed fa.go on an earlier lookup.
		zzSearchRaw(t, ctx, s, "Foofa", zzOverlay("fa", 1, "package zzfeed\n\n// stale V1\nfunc Foofa() {}\n"), true, 0)

		// Rename with HasOverlays=false must close the previously fed overlay
		// before calling gopls, just as Search/Def/Refs/At do.
		_, _ = zzCall(ctx, s, remote.OpLookupRename, remote.LookupRenameReq{
			Path:        "fa.go",
			Line:        3,
			Col:         6,
			NewName:     "Bar",
			HasOverlays: false,
		})

		o.mu.Lock()
		closed := append([]string(nil), o.closed...)
		o.mu.Unlock()
		if !slices.Contains(closed, "fa.go") {
			t.Errorf("Rename with HasOverlays=false left previously fed fa.go open in gopls (closed=%q)", closed)
		}
	})
}
