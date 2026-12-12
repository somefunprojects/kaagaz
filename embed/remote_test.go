package embed

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

func TestRemoteOpenAndLocalStateDir(t *testing.T) {
	remoteRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(remoteRoot, "hello.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	localStateDir := t.TempDir()

	srv, err := server.New(server.Options{
		Root:         remoteRoot,
		WorkspaceID:  "ws-embed",
		Machine:      "remote-box",
		PollInterval: 30 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var connMu sync.Mutex
	var srvConn net.Conn
	allowNext := make(chan struct{})
	first := true

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: remoteRoot,
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			connMu.Lock()
			isFirst := first
			first = false
			connMu.Unlock()
			if !isFirst {
				select {
				case <-allowNext:
				case <-dctx.Done():
					return nil, dctx.Err()
				}
			}
			c1, c2 := net.Pipe()
			connMu.Lock()
			srvConn = c2
			connMu.Unlock()
			go func() { _ = srv.ServeStream(ctx, c2) }()
			return c1, nil
		},
		BackoffMin:   20 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	opened := make(chan Event, 4)
	fm := &fakeMaker{}
	ed, err := newEditor(Options{
		Root:     remoteRoot,
		Remote:   client,
		StateDir: localStateDir,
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
		closeOK(t, ed)
		<-ed.Done()
	}()

	if err := ed.Attach(0); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("hello.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}

	select {
	case ev := <-opened:
		if ev.Kind != EvOpened || ev.Path != "hello.go" {
			t.Fatalf("expected EvOpened hello.go, got %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for EvOpened")
	}

	ws := ed.cl.ws.Load()
	if ws == nil {
		t.Fatalf("expected workspace to be created")
	}
	if ws.LinkStatus() != "" {
		t.Fatalf("expected empty LinkStatus while connected, got %q", ws.LinkStatus())
	}

	// Verify local StateDir has comments/session directory on client machine.
	if _, err := os.Stat(filepath.Join(localStateDir, "comments")); err != nil {
		t.Fatalf("expected local StateDir comments dir to exist: %v", err)
	}

	// Disconnect server pipe -> LinkStatus banner appears.
	connMu.Lock()
	_ = srvConn.Close()
	connMu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ws.LinkStatus() != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if ws.LinkStatus() == "" {
		t.Fatalf("expected non-empty LinkStatus banner while reconnecting")
	}

	// Allow reconnect -> LinkStatus banner clears.
	close(allowNext)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ws.LinkStatus() == "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if ws.LinkStatus() != "" {
		t.Fatalf("expected LinkStatus to clear on reconnect, got %q", ws.LinkStatus())
	}
}

func TestRemoteEmbedWiringAndDTRelay(t *testing.T) {
	remoteRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(remoteRoot, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(remoteRoot, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteRoot, "hello.go"), []byte("package main\n\nfunc EmbedNeedle() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteRoot, "hello_test.go"), []byte("package main\n\nfunc TestEmbedNeedle() {\n\tEmbedNeedle()\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteRoot, "sub", "other.go"), []byte("package sub\n\nvar X = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	localStateDir := t.TempDir()

	srv, err := server.New(server.Options{
		Root:         remoteRoot,
		WorkspaceID:  "ws-embed-p2",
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

	dtL := inproc.Listen("embed-dt-p2")
	defer dtL.Close()
	go func() { _ = srv.ServeDTListener(ctx, dtL) }()

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: remoteRoot,
		Dial: func(context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() { _ = srv.ServeStream(ctx, c2) }()
			return c1, nil
		},
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	// Create embed.Editor WITHOUT calling ed.Serve(...).
	opened := make(chan Event, 8)
	fm := &fakeMaker{}
	ed, err := newEditor(Options{
		Root:     remoteRoot,
		Remote:   client,
		StateDir: localStateDir,
		OnEvent: func(ev Event) {
			if ev.Kind == EvOpened || ev.Kind == EvOpenFailed {
				opened <- ev
			}
		},
	}, fm.make)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.Attach(0); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("hello.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-opened:
		if ev.Kind != EvOpened || ev.Path != "hello.go" {
			t.Fatalf("expected EvOpened hello.go, got %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for EvOpened")
	}

	// Connect a real wire.Client (stock dt client) to ServeDTListener.
	rw, err := dtL.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dtClient, err := wire.NewClient(ctx, rw, wire.Options{
		Peer:      "dt-embed-test",
		Workspace: wire.Workspace{ID: "ws-embed-p2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer dtClient.Close()

	// 1. dt open with canonical remote-absolute path (/private/var/... on macOS) opens in embed.Editor.
	vi, err := dtClient.Show(ctx, wire.ShowRequest{
		Kind: wire.ShowFile,
		Ref:  wire.Ref{Path: filepath.Join(srv.Root(), "sub", "other.go"), Lines: &wire.LineRange{From: 2, To: 3}},
		From: wire.Origin{Program: "dt open"},
	})
	if err != nil {
		t.Fatalf("dt open sub/other.go: %v", err)
	}
	if vi.Path != "sub/other.go" {
		t.Fatalf("expected sub/other.go, got %+v", vi)
	}

	// 2. dt search runs locally on server, and dt search --show relays Show(ShowRefs) to embed.Editor.
	sr, err := dtClient.Search(ctx, wire.SearchRequest{Pattern: "EmbedNeedle"})
	if err != nil {
		t.Fatalf("dt search: %v", err)
	}
	refs, _ := wire.HitRefs(sr)
	if len(refs) < 2 {
		t.Fatalf("expected >= 2 search refs, got %+v", refs)
	}
	showRes, err := dtClient.Show(ctx, wire.ShowRequest{
		Kind:  wire.ShowRefs,
		Refs:  refs,
		Hits:  true,
		Title: "EmbedNeedle",
		From:  wire.Origin{Program: "dt search"},
	})
	if err != nil {
		t.Fatalf("dt search --show: %v", err)
	}
	if len(showRes.Refs) < 2 {
		t.Fatalf("expected multibuffer refs in ViewInfo, got %+v", showRes)
	}

	// 3. dt comment adds a draft comment in embed.Editor's local Book.
	ci, err := dtClient.Comment(ctx, wire.CommentRequest{
		Ref:  wire.Ref{Path: filepath.Join(remoteRoot, "hello.go"), Lines: &wire.LineRange{From: 3, To: 3}},
		Body: "remote comment",
		From: wire.Origin{Program: "dt comment"},
	})
	if err != nil || ci.Drafts != 1 {
		t.Fatalf("dt comment: ci=%+v err=%v", ci, err)
	}

	// 4. dt resolve checks both a valid remote path and an out-of-workspace path.
	res, err := dtClient.Resolve(ctx, wire.ResolveRequest{
		Refs: []wire.Ref{
			{Path: filepath.Join(srv.Root(), "hello.go"), Lines: &wire.LineRange{From: 1, To: 2}},
			{Path: "../escape.go"},
		},
	})
	if err != nil || len(res.Items) != 2 {
		t.Fatalf("dt resolve: res=%+v err=%v", res, err)
	}
	if res.Items[0].State != wire.Found || res.Items[0].Path != "hello.go" {
		t.Fatalf("expected Found hello.go, got %+v", res.Items[0])
	}
	if res.Items[1].State != wire.Outside {
		t.Fatalf("expected Outside for ../escape.go, got %+v", res.Items[1])
	}

	// 5. Closing embed.Editor unregisters it cleanly from remote.Client.
	closeOK(t, ed)
	<-ed.Done()

	if _, err := dtClient.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "hello.go"}}); !errors.Is(err, wire.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported after embed.Close(), got %v", err)
	}
}

func TestRemoteDTOpenBeforeHostOpen(t *testing.T) {
	remoteRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(remoteRoot, "first.go"), []byte("package first\n\nfunc First() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(server.Options{Root: remoteRoot, WorkspaceID: "ws-early", PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	dtL := inproc.Listen("embed-dt-early")
	defer dtL.Close()
	go func() { _ = srv.ServeDTListener(ctx, dtL) }()

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: remoteRoot,
		Dial: func(context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() { _ = srv.ServeStream(ctx, c2) }()
			return c1, nil
		},
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	fm := &fakeMaker{}
	ed, err := newEditor(Options{Root: remoteRoot, Remote: client}, fm.make)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		closeOK(t, ed)
		<-ed.Done()
	}()
	if err := ed.Attach(0); err != nil {
		t.Fatal(err)
	}

	// Do NOT call ed.Open; send dt open first.
	rw, err := dtL.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dtClient, err := wire.NewClient(ctx, rw, wire.Options{
		Peer:      "dt-early",
		Workspace: wire.Workspace{ID: "ws-early"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer dtClient.Close()

	vi, err := dtClient.Show(ctx, wire.ShowRequest{
		Kind: wire.ShowFile,
		Ref:  wire.Ref{Path: filepath.Join(srv.Root(), "first.go"), Lines: &wire.LineRange{From: 1, To: 3}},
	})
	if err != nil {
		t.Fatalf("dt open before host Open: %v", err)
	}
	if vi.Path != "first.go" {
		t.Fatalf("expected first.go, got %+v", vi)
	}
}
