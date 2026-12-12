package front

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/workspace"
)

// TestZZP1ReviewSentAtDropsNewerContentFromOlderWalk reproduces the shared
// folder.sentAt bug (lookup/front/query.go:132): two windows on the same
// worktree share one folder record (f.sent, f.sentAt) in front.Shared, while
// each holds its own workspace.Workspace. If window 2's walk started earlier
// (Checked = t0) than window 1's walk (Checked = t1 > t0), but read c.go
// after c.go changed on disk (V2 vs window 1's V1), window 2's query hits
// snap.Checked.Before(f.sentAt) and skips DidChangeWatchedFiles completely.
// Gopls never hears about c.go's V2 content (even with LookupWalkFirst=true).
func TestZZP1ReviewSentAtDropsNewerContentFromOlderWalk(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	write(t, filepath.Join(root, "c.go"), "package a\n\nvar C = 1\n")

	ws1, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	ws2, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate window 2's walk starting at t0 (before window 1's t1), but
	// seeing c.go = V2 while window 1's walk (started at t1) saw c.go = V1.
	snap1, err := ws1.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "c.go"), "package a\n\nvar C = 2\n")
	snap2, err := ws2.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Make snap2.Checked earlier than snap1.Checked, as happens when ws2
	// starts its walk before ws1 starts and finishes, and c.go changes on
	// disk in between.
	older := *snap2
	older.Checked = snap1.Checked.Add(-50 * time.Millisecond)

	fr := New(fk.options())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
	h1 := fr.Handle(root, ModeGopls, nil)
	h2 := fr.Handle(root, ModeGopls, nil)

	// Window 1 feeds snap1 (c.go = V1, Checked = t1).
	if _, err := h1.Definition(context.Background(), atCall(root), snap1); err != nil {
		t.Fatal(err)
	}
	// Window 2 queries with older (c.go = V2, Checked = t0 < t1).
	if _, err := h2.Definition(context.Background(), atCall(root), &older); err != nil {
		t.Fatal(err)
	}

	watched := fk.methods("workspace/didChangeWatchedFiles")
	sentC := false
	for _, r := range watched {
		if strings.Contains(string(r.Params), "c.go") {
			sentC = true
		}
	}
	if !sentC {
		t.Fatalf("didChangeWatchedFiles for c.go was dropped because snap.Checked (%v) < f.sentAt (%v); watched=%v",
			older.Checked, snap1.Checked, watched)
	}
}

// TestZZP1ReviewHandleGoplsRace reproduces the data race on folder.loaded
// between Handle.Gopls() (lookup/front/handle.go:307 calling f.live() without
// holding f.mu) and Front.feed() (lookup/front/query.go:118 writing
// f.loaded = cl under f.mu only, without r.mu). Fails under -race.
func TestZZP1ReviewHandleGoplsRace(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	fr := New(fk.options())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
	h := fr.Handle(root, ModeGopls, nil)

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_ = h.Gopls()
			}
		}
	}()
	for range 8 {
		_, _ = h.Definition(context.Background(), atCall(root), snap)
		h.StopNow()
	}
	close(stop)
	wg.Wait()
}
