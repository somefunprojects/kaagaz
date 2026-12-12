package remote_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
)

func TestRemoteSymbolsEndToEndSubdirAndDisconnect(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "outside.go"), []byte("package out\nfunc OutsideRepoFunc() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "sub", "a.go"), []byte("package sub\ntype Widget struct { Label string }\nfunc (w *Widget) Draw() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	subRoot := filepath.Join(repo, "sub")

	srv, err := server.New(server.Options{
		Root:         subRoot,
		WorkspaceID:  "ws-sym-sub",
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var serverConn net.Conn
	dialed := false
	rc, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:      "/remote/sub",
		Workspace: wire.Workspace{ID: "ws-sym-sub"},
		Dial: func(ctx context.Context) (io.ReadWriteCloser, error) {
			if dialed {
				return nil, fmt.Errorf("disconnected")
			}
			dialed = true
			c1, c2 := net.Pipe()
			serverConn = c2
			go func() { _ = srv.ServeStream(ctx, c2) }()
			return c1, nil
		},
		PingInterval: -1,
		BackoffMin:   5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()

	// Query symbols: must return only symbols inside sub/ with stripped paths.
	resp, err := rc.Symbols(ctx, "Widget", 50)
	if err != nil {
		t.Fatalf("Symbols(Widget) failed: %v", err)
	}
	if len(resp.Symbols) == 0 {
		t.Fatalf("expected Widget symbols, got %+v", resp)
	}
	for _, s := range resp.Symbols {
		if s.Path != "a.go" {
			t.Fatalf("unexpected symbol path outside sub: %+v", s)
		}
	}

	// Ensure outside.go is never returned even on empty query.
	all, err := rc.Symbols(ctx, "", 50)
	if err != nil {
		t.Fatalf("Symbols('') failed: %v", err)
	}
	for _, s := range all.Symbols {
		if s.Name == "OutsideRepoFunc" || s.Path != "a.go" {
			t.Fatalf("leaked symbol outside sub: %+v", s)
		}
	}

	// Disconnect and verify fast-fail.
	_ = serverConn.Close()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if rc.Status().State != remote.StateConnected {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := rc.Symbols(ctx, "Widget", 50); err == nil {
		t.Fatal("expected error calling Symbols while disconnected")
	}
}

func TestRemoteSymbolsRespectsNegotiatedMaxFrame(t *testing.T) {
	root := t.TempDir()
	var body string
	body = "package p\n"
	for i := range 200 {
		body += fmt.Sprintf("func LongSymbolNameNumber_%03d_PaddingForFrameLimit() {}\n", i)
	}
	if err := os.WriteFile(filepath.Join(root, "many.go"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         root,
		WorkspaceID:  "ws-sym-frame",
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	go func() { _ = srv.ServeStream(ctx, c2) }()

	peer, err := wire.NewPeer(ctx, c1, nil, wire.PeerOptions{
		Peer:         "small-frame-sym-client",
		MaxFrame:     4096,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()

	var resp remote.SymbolsResp
	if err := peer.Call(ctx, remote.OpIndexSymbols, remote.SymbolsReq{Query: "", Limit: 200}, &resp); err != nil {
		t.Fatalf("index.symbols failed instead of truncating to MaxFrame=4096: %v", err)
	}
	if !resp.Truncated || len(resp.Symbols) == 0 || len(resp.Symbols) >= 200 {
		t.Fatalf("expected truncated subset of symbols, got len=%d truncated=%v notes=%v", len(resp.Symbols), resp.Truncated, resp.Notes)
	}
	if len(resp.Notes) == 0 {
		t.Fatalf("expected honest truncation note, got %+v", resp)
	}
}
