package server

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/wire"
)

// TestZZXfamR1KeptOpenHidesRefusedCloseAndLeaksStale: keeping f.sent files open
// whenever omitted > 0 in updateWith has two bugs:
//   - hides_refused_close: once gopls refuses to close a saved buffer ("still
//     open in gopls"), a later request with Omitted > 0 hits continue before
//     f.ov.Close, neither retrying the close nor emitting the "still open in
//     gopls" warning (regressing commit 3808d5e6a).
//   - saved_file_leaks_stale_text: a previously fed file that has since been
//     saved (absent from Overlays) is never closed across subsequent Omitted > 0
//     requests, leaving gopls on its stale pre-save text indefinitely with no
//     "still open in gopls" warning.
func TestZZXfamR1KeptOpenHidesRefusedCloseAndLeaksStale(t *testing.T) {
	zzNoGopls(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	t.Run("hides_refused_close", func(t *testing.T) {
		repo := zzFeedRepo(t, []string{"fa", "fb"})
		s := zzFeedServer(t, repo, &zzFeedOpener{})
		o := &zzRefuseCloseOpener{}
		s.lkMu.Lock()
		s.lkFeed.ov = o
		s.lkMu.Unlock()

		// Feed fa.go, then save it: close is refused and said.
		zzSearchRaw(t, ctx, s, "Foofa", zzOverlay("fa", 3, "package zzfeed\n\n// unsaved\nfunc Foofa() {}\n"), true, 0)
		if r := zzSearchRaw(t, ctx, s, "Foofa", nil, true, 0); !zzSaysUnclosed(r) {
			t.Fatalf("baseline refused close not reported: %q", r.Notes)
		}

		// Subsequent request with Omitted=1 must still retry the refused close
		// and report that fa.go is still open in gopls.
		_, before := o.counts()
		r := zzSearchRaw(t, ctx, s, "Foofa", []remote.DirtyOverlay{{Path: "fb.go", Rev: 1, Large: true}}, true, 1)
		if !zzSaysUnclosed(r) {
			t.Errorf("request with Omitted=1 hid previously refused close of fa.go: notes=%q", r.Notes)
		}
		if _, after := o.counts(); after == before {
			t.Errorf("request with Omitted=1 did not retry refused close of fa.go (closes=%d)", after)
		}
	})

	t.Run("saved_file_leaks_stale_text", func(t *testing.T) {
		repo := zzFeedRepo(t, []string{"fa", "fb"})
		o := &zzFeedOpener{}
		s := zzFeedServer(t, repo, o)

		// Request 1: fa.go is unsaved with stale V1 and fed to gopls.
		zzSearchRaw(t, ctx, s, "Foofa", zzOverlay("fa", 1, "package zzfeed\n\n// stale V1\nfunc Foofa() {}\n"), true, 0)

		// fa.go is now saved (absent from Overlays), while other files overflow
		// the frame across subsequent requests (Omitted=1).
		var lastNote []string
		for range 3 {
			r := zzSearchRaw(t, ctx, s, "Foofa", []remote.DirtyOverlay{{Path: "fb.go", Rev: 2, Large: true}}, true, 1)
			lastNote = r.Notes
		}

		o.mu.Lock()
		closed := append([]string(nil), o.closed...)
		o.mu.Unlock()

		if !slices.Contains(closed, "fa.go") && !zzSaysUnclosed(wire.LookupResult{Notes: lastNote}) {
			t.Errorf("saved fa.go stayed open in gopls with stale V1 across 3 Omitted=1 requests without ever closing or warning (closed=%q, notes=%q)", closed, lastNote)
		}
	})
}
