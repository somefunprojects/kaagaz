package embed

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

func setupRemoteBeforeHostOpen(t *testing.T, wsID string) (*Editor, *wire.Client, string, func()) {
	t.Helper()
	remoteRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(remoteRoot, "first.go"), []byte("package first\n\nfunc First() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(server.Options{Root: remoteRoot, WorkspaceID: wsID, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)

	dtL := inproc.Listen("embed-rev-p2-" + wsID)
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
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	fm := &fakeMaker{}
	ed, err := newEditor(Options{Root: remoteRoot, Remote: client}, fm.make)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.Attach(0); err != nil {
		t.Fatal(err)
	}

	rw, err := dtL.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dtClient, err := wire.NewClient(ctx, rw, wire.Options{
		Peer:      "dt-rev-p2",
		Workspace: wire.Workspace{ID: wsID},
	})
	if err != nil {
		t.Fatal(err)
	}

	cleanup := func() {
		dtClient.Close()
		closeOK(t, ed)
		<-ed.Done()
		client.Close()
		dtL.Close()
		cancel()
		srv.Close()
	}
	return ed, dtClient, srv.Root(), cleanup
}

// TestRevRemoteResolveBeforeHostOpenPreservesMissingAndOutside proves that
// remoteEditor.Resolve before Editor.Open fails with RPC errors (ErrNotFound /
// ErrOutside / ErrBusy) instead of returning wire.Resolution with per-item
// wire.Missing / wire.Outside / wire.Found states.
func TestRevRemoteResolveBeforeHostOpenPreservesMissingAndOutside(t *testing.T) {
	_, dtClient, srvRoot, cleanup := setupRemoteBeforeHostOpen(t, "ws-rev-resolve-early")
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Refs where the first item is missing and the second is outside must
	// still return a wire.Resolution (never turn into an RPC error).
	res, err := dtClient.Resolve(ctx, wire.ResolveRequest{
		Refs: []wire.Ref{
			{Path: filepath.Join(srvRoot, "missing.go")},
			{Path: "../escape.go"},
			{Path: filepath.Join(srvRoot, "first.go"), Lines: &wire.LineRange{From: 1, To: 2}},
		},
	})
	if err != nil {
		t.Fatalf("Resolve before host Open returned RPC error instead of wire.Resolution: %v", err)
	}
	if len(res.Items) != 3 {
		t.Fatalf("expected 3 resolved items, got %+v", res.Items)
	}
	if res.Items[0].State != wire.Missing {
		t.Fatalf("expected Missing for missing.go, got %+v", res.Items[0])
	}
	if res.Items[1].State != wire.Outside {
		t.Fatalf("expected Outside for ../escape.go, got %+v", res.Items[1])
	}
	if res.Items[2].State != wire.Found || res.Items[2].Path != "first.go" {
		t.Fatalf("expected Found first.go, got %+v", res.Items[2])
	}
}

// TestRevRemoteShowRefsTextBeforeHostOpen proves that remoteEditor.Show(ShowRefs)
// with Text (and no Refs slice) before Editor.Open fails with wire.ErrBusy
// because firstShowPath ignores Request.Text.
func TestRevRemoteShowRefsTextBeforeHostOpen(t *testing.T) {
	_, dtClient, _, cleanup := setupRemoteBeforeHostOpen(t, "ws-rev-showrefs-text")
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	vi, err := dtClient.Show(ctx, wire.ShowRequest{
		Kind: wire.ShowRefs,
		Text: "see first.go:1-2 here",
	})
	if err != nil {
		t.Fatalf("Show(ShowRefs, Text) before host Open failed: %v", err)
	}
	if vi.Path != "first.go" {
		t.Fatalf("expected first.go, got %+v", vi)
	}
}

// TestRevRemoteDTBridgeSymlinkDotDotAndTextConfinement proves two confinement/
// normalization bugs in dtBridge when relaying Refs and Text to embed.Editor:
//  1. A symlink pointing outside Root followed by ".." (escape_dir/../first.go)
//     fails s.confine on the server, so dtBridge.normalizeRefs leaves it
//     unmodified; ui.Control.resolveRemote then lexically path.Cleans it to
//     "first.go" and reports wire.Found instead of wire.Outside.
//  2. Show(ShowRefs) and Resolve with Text containing a symlink-plus-".." path
//     inside Root (deep/../c.go:1 where deep -> a/b) are not normalized by
//     dtBridge, so resolveRemote lexically collapses deep/.. to missing c.go
//     instead of finding a/c.go.
func TestRevRemoteDTBridgeSymlinkDotDotAndTextConfinement(t *testing.T) {
	ed, dtClient, srvRoot, cleanup := setupRemoteBeforeHostOpen(t, "ws-rev-symlink-dotdot")
	defer cleanup()

	outsideDir := t.TempDir()
	if err := os.Symlink(outsideDir, filepath.Join(srvRoot, "escape_dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(srvRoot, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srvRoot, "a", "c.go"), []byte("package a\n\nvar C = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(srvRoot, "a", "b"), filepath.Join(srvRoot, "deep")); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Ensure workspace is already open so we test dtBridge + resolveRemote directly.
	if _, err := dtClient.Show(ctx, wire.ShowRequest{
		Kind: wire.ShowFile,
		Ref:  wire.Ref{Path: "first.go"},
	}); err != nil {
		t.Fatalf("seed Show(first.go): %v", err)
	}
	_ = ed

	// 1. escape_dir/../first.go resolves to <outsideDir>/../first.go (outside Root),
	// NOT <Root>/first.go. Resolve must report wire.Outside, never wire.Found.
	res, err := dtClient.Resolve(ctx, wire.ResolveRequest{
		Refs: []wire.Ref{
			{Path: "escape_dir/../first.go", Lines: &wire.LineRange{From: 1, To: 1}},
		},
	})
	if err != nil {
		t.Fatalf("Resolve(escape_dir/../first.go): %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].State != wire.Outside {
		t.Fatalf("escape_dir/../first.go must resolve to wire.Outside, got %+v", res.Items)
	}

	// 2. deep/../c.go:1 in Text resolves via symlink deep -> a/b to a/c.go:1.
	resText, err := dtClient.Resolve(ctx, wire.ResolveRequest{
		Text: "check deep/../c.go:1 please",
	})
	if err != nil {
		t.Fatalf("Resolve(Text): %v", err)
	}
	if len(resText.Items) != 1 || resText.Items[0].State != wire.Found || resText.Items[0].Path != "a/c.go" {
		t.Fatalf("Resolve(Text deep/../c.go:1) expected Found a/c.go, got %+v", resText.Items)
	}
}
