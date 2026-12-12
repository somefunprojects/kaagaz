package embed

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/ui"
)

func TestRemoteEmptyBasePinnedAtNewBeforeFirstOpenAndAcrossReconnect(t *testing.T) {
	remoteRepo := t.TempDir()
	baseGit(t, remoteRepo, "init", "-q", "-b", "main")
	baseWrite(t, remoteRepo, "app.go", "package app\n\nfunc V() int { return 1 }\n")
	baseGit(t, remoteRepo, "add", ".")
	baseGit(t, remoteRepo, "commit", "-q", "-m", "base")
	pinnedBase := baseGit(t, remoteRepo, "rev-parse", "HEAD")

	srv, err := server.New(server.Options{
		Root:         remoteRepo,
		WorkspaceID:  "ws-embed-pin-reconnect",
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

	var connMu sync.Mutex
	var activeSrvConn net.Conn
	dials := 0

	virtualRoot := "/remote/host/project"
	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: virtualRoot,
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			connMu.Lock()
			activeSrvConn = c2
			dials++
			connMu.Unlock()
			go func() { _ = srv.ServeStream(dctx, c2) }()
			return c1, nil
		},
		PingInterval: -1,
		BackoffMin:   20 * time.Millisecond,
		BackoffMax:   50 * time.Millisecond,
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

	// Agent edits and commits AFTER New and BEFORE the first Open!
	baseWrite(t, remoteRepo, "app.go", "package app\n\nfunc V() int { return 2 }\n")
	baseGit(t, remoteRepo, "commit", "-q", "-am", "commit before open")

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

	deadline := time.Now().Add(4 * time.Second)
	var firstText string
	for time.Now().Before(deadline) {
		firstText = readReviewText()
		if strings.Contains(firstText, pinnedBase[:12]) && strings.Contains(firstText, "app.go") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(firstText, pinnedBase[:12]) || !strings.Contains(firstText, "app.go") {
		t.Fatalf("review before-open commit missed pinnedBase %s:\n%s", pinnedBase[:12], firstText)
	}

	// Force disconnect, reconnect, commit again, and reload: pinnedBase must hold.
	connMu.Lock()
	_ = activeSrvConn.Close()
	connMu.Unlock()

	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		connMu.Lock()
		d := dials
		connMu.Unlock()
		if d >= 2 && client.Status().State == remote.StateConnected {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if client.Status().State != remote.StateConnected {
		t.Fatal("client did not reconnect")
	}

	if err := os.WriteFile(filepath.Join(remoteRepo, "after_reconnect.txt"), []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	baseGit(t, remoteRepo, "add", "after_reconnect.txt")
	baseGit(t, remoteRepo, "commit", "-q", "-m", "after reconnect commit")

	deadline = time.Now().Add(4 * time.Second)
	var after string
	for time.Now().Before(deadline) {
		if err := ed.Run(CmdReviewReload); err != nil {
			t.Fatal(err)
		}
		after = readReviewText()
		if strings.Contains(after, "after_reconnect.txt") {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if !strings.Contains(after, pinnedBase[:12]) || !strings.Contains(after, "app.go") || !strings.Contains(after, "after_reconnect.txt") {
		t.Fatalf("review after reconnect did not keep pinned base %s:\n%s", pinnedBase[:12], after)
	}
}
