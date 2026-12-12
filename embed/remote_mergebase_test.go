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

// TestMBRemoteFeatureBranchAcrossReconnectAndCommits verifies that remote
// Options.Base "" on a feature branch computes the merge base with main before
// Open, across reconnects, and across commits on the feature branch.
func TestMBRemoteFeatureBranchAcrossReconnectAndCommits(t *testing.T) {
	remoteRepo := t.TempDir()
	baseGit(t, remoteRepo, "init", "-q", "-b", "main")
	baseWrite(t, remoteRepo, "app.go", "package app\n\nfunc V() int { return 1 }\n")
	baseGit(t, remoteRepo, "add", ".")
	baseGit(t, remoteRepo, "commit", "-q", "-m", "base")
	mergeBase := baseGit(t, remoteRepo, "rev-parse", "HEAD")
	baseGit(t, remoteRepo, "switch", "-q", "-c", "feat")

	srv, err := server.New(server.Options{
		Root:         remoteRepo,
		WorkspaceID:  "ws-mb-remote-feat",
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

	// Commit on feat before first Open.
	baseWrite(t, remoteRepo, "app.go", "package app\n\nfunc V() int { return 2 }\n")
	baseGit(t, remoteRepo, "commit", "-q", "-am", "feat before open")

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

	wantHead := "base " + mergeBase[:12] + " · merge base with main"
	var firstText string
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		firstText = readReviewText()
		if strings.Contains(firstText, wantHead) && strings.Contains(firstText, "app.go") {
			break
		}
	}
	if !strings.Contains(firstText, wantHead) || !strings.Contains(firstText, "app.go") {
		t.Fatalf("initial remote feat review missed %q:\n%s", wantHead, firstText)
	}

	// Disconnect, reconnect, commit again on feat, and reload.
	connMu.Lock()
	_ = activeSrvConn.Close()
	connMu.Unlock()

	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(15 * time.Millisecond) {
		connMu.Lock()
		d := dials
		connMu.Unlock()
		if d >= 2 && client.Status().State == remote.StateConnected {
			break
		}
	}
	if client.Status().State != remote.StateConnected {
		t.Fatal("client did not reconnect")
	}
	if err := os.WriteFile(filepath.Join(remoteRepo, "after_reconnect.txt"), []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	baseGit(t, remoteRepo, "add", "after_reconnect.txt")
	baseGit(t, remoteRepo, "commit", "-q", "-m", "feat after reconnect")

	var after string
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(40 * time.Millisecond) {
		if err := ed.Run(CmdReviewReload); err != nil {
			t.Fatal(err)
		}
		after = readReviewText()
		if strings.Contains(after, "after_reconnect.txt") {
			break
		}
	}
	if !strings.Contains(after, wantHead) || !strings.Contains(after, "app.go") || !strings.Contains(after, "after_reconnect.txt") {
		t.Fatalf("remote feat review after reconnect missed %q:\n%s", wantHead, after)
	}
}

// TestMBRemoteNonGitFolderPlainReason verifies that a remote non-git folder
// shows the plain "this folder is not in a git work tree" reason, never a raw
// git error.
func TestMBRemoteNonGitFolderPlainReason(t *testing.T) {
	plainDir := t.TempDir()
	baseWrite(t, plainDir, "a.go", "package a\n")
	srv, err := server.New(server.Options{
		Root:         plainDir,
		WorkspaceID:  "ws-mb-remote-nongit",
		Machine:      "remote-box",
		PollInterval: 30 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	virtualRoot := "/remote/host/nongit"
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
	fm := &fakeMaker{}
	ed, err := newEditor(Options{Root: virtualRoot, Remote: client, StateDir: t.TempDir()}, fm.make)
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
	if err := ed.Open("a.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	var txt string
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		done := make(chan struct{})
		ed.cl.do(func(_ port.Host, w *ui.Workspace) {
			txt = w.ReviewText()
			close(done)
		})
		<-done
		if strings.Contains(txt, "this folder is not in a git work tree") {
			break
		}
	}
	if txt != "Review unavailable: this folder is not in a git work tree.\n" {
		t.Fatalf("remote non-git review text = %q", txt)
	}
}
