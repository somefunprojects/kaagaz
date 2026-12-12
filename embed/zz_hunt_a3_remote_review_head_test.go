package embed

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/ui"
)

// BIG: Options.Base "" promises (R89, embed/embed.go, base_head_test.go) that
// the review base is pinned to the commit HEAD names when New is called, so
// commits made later by an agent never move the base or erase reviewed work.
// In embed/embed.go, HEAD pinning only runs for filestore.Local and is skipped
// when Options.Remote != nil, leaving e.base == "". When the remote agent
// commits, the next review reload sends Base: "" and the server resolves HEAD
// to the new commit, making the agent's committed changes disappear from the
// review.
func TestZZHuntA3RemoteEmptyBasePinnedAcrossAgentCommit(t *testing.T) {
	remoteRepo := t.TempDir()
	baseGit(t, remoteRepo, "init", "-q", "-b", "main")
	baseWrite(t, remoteRepo, "app.go", "package app\n\nfunc V() int { return 1 }\n")
	baseGit(t, remoteRepo, "add", ".")
	baseGit(t, remoteRepo, "commit", "-q", "-m", "base")
	pinnedBase := baseGit(t, remoteRepo, "rev-parse", "HEAD")

	// Modify app.go before opening the editor.
	baseWrite(t, remoteRepo, "app.go", "package app\n\nfunc V() int { return 2 }\n")

	srv, err := server.New(server.Options{
		Root:         remoteRepo,
		WorkspaceID:  "ws-embed-head-pin",
		Machine:      "remote-box",
		PollInterval: 30 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	virtualRoot := "/remote/host/project"
	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: virtualRoot,
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() { _ = srv.ServeStream(dctx, c2) }()
			return c1, nil
		},
		PingInterval: -1,
		BackoffMin:   5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	opened := make(chan Event, 8)
	fm := &fakeMaker{}
	ed, err := newEditor(Options{
		Root:     virtualRoot,
		Remote:   client,
		StateDir: t.TempDir(),
		// Base is intentionally empty: must pin to pinnedBase at New.
		OnEvent: func(ev Event) {
			if ev.Kind == EvOpened || ev.Kind == EvOpenFailed {
				opened <- ev
			}
		},
	}, fm.make)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ed.CloseDiscard()
		<-ed.Done()
	}()
	if err := ed.Attach(0); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("app.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-opened:
		if ev.Kind != EvOpened {
			t.Fatalf("expected EvOpened, got %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for EvOpened")
	}
	// a review not shown does no work (front, 2026-11-26): show it
	if err := ed.Run(CmdReviewPane); err != nil {
		t.Fatal(err)
	}

	readReviewText := func() string {
		var txt string
		done := make(chan struct{})
		ed.cl.do(func(_ port.Host, w *ui.Workspace) {
			txt = w.ReviewText()
			close(done)
		})
		<-done
		return txt
	}

	// Wait for the initial review to load against pinnedBase.
	deadline := time.Now().Add(4 * time.Second)
	var initial string
	for time.Now().Before(deadline) {
		initial = readReviewText()
		if strings.Contains(initial, pinnedBase[:12]) && strings.Contains(initial, "app.go") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(initial, pinnedBase[:12]) || !strings.Contains(initial, "app.go") {
		t.Fatalf("initial review did not name base %s and app.go:\n%s", pinnedBase[:12], initial)
	}

	// Now the remote agent commits app.go (moving HEAD forward) and adds a
	// probe file so we know a subsequent reload has completed.
	baseGit(t, remoteRepo, "commit", "-q", "-am", "agent commit")
	newHead := baseGit(t, remoteRepo, "rev-parse", "HEAD")
	if newHead == pinnedBase {
		t.Fatal("expected HEAD to move after commit")
	}
	if err := os.WriteFile(filepath.Join(remoteRepo, "probe.txt"), []byte("probe\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Reload the review and wait until the reload observes probe.txt.
	deadline = time.Now().Add(4 * time.Second)
	var after string
	for time.Now().Before(deadline) {
		if err := ed.Run(CmdReviewReload); err != nil {
			t.Fatal(err)
		}
		after = readReviewText()
		if strings.Contains(after, "probe.txt") {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if !strings.Contains(after, "probe.txt") {
		t.Fatalf("review reload did not complete; text:\n%s", after)
	}
	if !strings.Contains(after, pinnedBase[:12]) || !strings.Contains(after, "app.go") {
		t.Fatalf("remote review base moved with HEAD (pinned=%s, newHead=%s); app.go disappeared:\n%s",
			pinnedBase[:12], newHead[:12], after)
	}
}
