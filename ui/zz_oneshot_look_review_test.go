package ui

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/wire"
)

// Reviewer (Gemini Neon), 2026-12-12, on t3/oneshot-look (ui/reviewtext.go, reviewTextOnce).
//
// BIG: reviewTextOnce wraps the look in safego.Catch("review text look", w.panicked)
// instead of w.layerPanicked("review", ...). In an embedded editor (embed),
// Config.OnPanic stops the whole editor (taking down open files, typing and
// saving), whereas Config.OnServiceDown("review", ...) reports the review layer
// down and keeps editing/saving running (R100), as lookAtTreeFor and runCheck do.
func TestZZOneshotLookPanicIsolatesReviewLayer(t *testing.T) {
	root, _ := makeGitNoFileRepo(t)
	var onPanic, onServiceDown atomic.Int32
	var downService, downWhat string
	var mu sync.Mutex
	w, ctl := newEmptyGitWorkspace(t, root, func(c *Config) {
		c.Strict = false // production default: R100 catches panics
		c.OnPanic = func(string, any, []byte) { onPanic.Add(1) }
		c.OnServiceDown = func(service, what string, _ any, _ []byte) {
			mu.Lock()
			downService, downWhat = service, what
			mu.Unlock()
			onServiceDown.Add(1)
		}
		c.ReviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
			panic("injected oneshot look panic")
		}
	})
	_ = w

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	v, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	if err != nil {
		t.Fatalf("premise: one-shot Show failed on panicking look: %v", err)
	}
	first, _, _ := strings.Cut(v.Text, "\n")
	wantHead := claim.NotCheckedReload(keyNameIn(w.keymapFor(w.keysCaptured.Load()), CmdReviewReload))
	if first != wantHead {
		t.Fatalf("premise: first line = %q, want %q", first, wantHead)
	}
	mu.Lock()
	svc, what := downService, downWhat
	mu.Unlock()
	if onPanic.Load() != 0 || onServiceDown.Load() != 1 || svc != "review" || !strings.Contains(what, "review text look") {
		t.Errorf("one-shot look panic called OnPanic=%d OnServiceDown=%d (service=%q, what=%q); want OnPanic=0 OnServiceDown=1 (service=\"review\", what containing \"review text look\")",
			onPanic.Load(), onServiceDown.Load(), svc, what)
	}
}

// BIG: reviewTextOnce neither skips the look when w.isClosed() became true
// during the load (line 129 omits !w.isClosed() after line 122 broke on it)
// nor tracks the look in w.bg (unlike spawnUnlessClosed, lookAtTreeFor, and
// runCheck). As a result:
//  1. Close during the load returns while reviewTextOnce still calls look /
//     Config.ReviewMoved afterward on the closed workspace.
//  2. Close during an in-flight look returns before the look finishes.
func TestZZOneshotLookRespectsClose(t *testing.T) {
	t.Run("close_during_load_skips_look", func(t *testing.T) {
		inLoad := make(chan struct{})
		releaseLoad := make(chan struct{})
		var lookCalls atomic.Int32
		const vroot = "/remote/oneshot-close-load"
		w, ctl := newEmptyGitWorkspace(t, vroot, func(c *Config) {
			c.RootCanonical = true
			c.Remote = true
			c.ReviewLoad = func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
				close(inLoad)
				<-releaseLoad
				cs, facts := makeSyntheticRemoteCS(vroot)
				return cs, facts, nil
			}
			c.ReviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
				lookCalls.Add(1)
				return "", nil
			}
		})

		done := make(chan error, 1)
		go func() {
			_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
			done <- err
		}()
		<-inLoad

		closeDone := make(chan struct{})
		go func() {
			w.Close()
			close(closeDone)
		}()
		for deadline := time.Now().Add(2 * time.Second); !w.isClosed() && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
		}
		if !w.isClosed() {
			close(releaseLoad)
			t.Fatal("premise: Close did not mark workspace closed")
		}
		close(releaseLoad)
		<-closeDone
		<-done

		if n := lookCalls.Load(); n != 0 {
			t.Errorf("ReviewMoved was called %d time(s) after Close marked the workspace closed during the one-shot load (want 0)", n)
		}
	})

	t.Run("close_waits_for_inflight_look", func(t *testing.T) {
		inLook := make(chan struct{})
		var lookDone atomic.Bool
		const vroot = "/remote/oneshot-close-look"
		w, ctl := newEmptyGitWorkspace(t, vroot, func(c *Config) {
			c.RootCanonical = true
			c.Remote = true
			c.ReviewLoad = func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
				cs, facts := makeSyntheticRemoteCS(vroot)
				return cs, facts, nil
			}
			c.ReviewMoved = func(ctx context.Context, _ *changeset.ChangeSet) (string, error) {
				close(inLook)
				select {
				case <-ctx.Done():
				case <-time.After(2 * time.Second):
				}
				time.Sleep(150 * time.Millisecond)
				lookDone.Store(true)
				return "", ctx.Err()
			}
		})

		done := make(chan error, 1)
		go func() {
			_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
			done <- err
		}()
		<-inLook

		w.Close()
		returnedBeforeLookDone := !lookDone.Load()
		<-done

		if returnedBeforeLookDone {
			t.Errorf("Workspace.Close() returned while the one-shot look (ReviewMoved) was still running; reviewTextOnce does not track the look in w.bg")
		}
	})
}
