package remote_test

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

func TestRemotePathsAndSearch(t *testing.T) {
	loadbudget.Watch(t)
	root := t.TempDir()
	// Make it a git worktree so .gitignore is honoured and .git is omitted.
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("ignored.go\nbuild/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "build", "gen.go"), []byte("package build\n// NeedleSymbol\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ignored.go"), []byte("package main\nfunc NeedleSymbol() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc NeedleSymbol() {\n\t// NeedleSymbol in comment\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main_test.go"), []byte("package main\n\nfunc TestNeedleSymbol() {\n\tNeedleSymbol()\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         root,
		WorkspaceID:  "ws-idx",
		Machine:      "mach-idx",
		PollInterval: 30 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var connMu sync.Mutex
	var srvConn net.Conn
	blockDial := make(chan struct{})
	firstDial := true

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: root,
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			connMu.Lock()
			isFirst := firstDial
			firstDial = false
			connMu.Unlock()
			if !isFirst {
				select {
				case <-blockDial:
					return nil, remote.ErrGone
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

	// 1. Paths(ctx, true) lists workspace files, respecting .gitignore and omitting .git.
	paths, err := client.Paths(ctx, true)
	if err != nil {
		t.Fatalf("Paths(true): %v", err)
	}
	if !slices.Contains(paths, "main.go") || !slices.Contains(paths, "main_test.go") {
		t.Fatalf("expected main.go and main_test.go in paths, got %v", paths)
	}
	for _, p := range paths {
		if p == "ignored.go" || p == "build/gen.go" || p == ".git/HEAD" {
			t.Fatalf("unexpected ignored or .git path in Paths: %q (all: %v)", p, paths)
		}
	}

	// Subsequent fresh call within 5s returns nil, nil (unchanged).
	freshPaths, err := client.Paths(ctx, true)
	if err != nil {
		t.Fatalf("second Paths(true): %v", err)
	}
	if freshPaths != nil {
		t.Fatalf("expected nil (unchanged) on immediate second fresh Paths, got %v", freshPaths)
	}

	// 2. Search finds code, test, and comment hits with line/col/text.
	res, err := client.Search(ctx, wire.SearchRequest{Pattern: "NeedleSymbol"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if res.Layer != wire.LayerIndex {
		t.Fatalf("expected layer %q, got %q", wire.LayerIndex, res.Layer)
	}
	if len(res.Groups) != 3 {
		t.Fatalf("expected 3 hit groups, got %d", len(res.Groups))
	}
	if res.Groups[0].Count == 0 || res.Groups[1].Count == 0 || res.Groups[2].Count == 0 {
		t.Fatalf("expected hits in code, tests, and strings/comments groups, got counts %d/%d/%d",
			res.Groups[0].Count, res.Groups[1].Count, res.Groups[2].Count)
	}
	// Verify hit details and that ignored.go was not searched.
	for _, g := range res.Groups {
		for _, h := range g.Hits {
			if h.Path == "ignored.go" || h.Path == "build/gen.go" {
				t.Fatalf("search leaked ignored file: %+v", h)
			}
			if h.Line <= 0 || h.Col <= 0 || h.Text == "" {
				t.Fatalf("incomplete hit: %+v", h)
			}
		}
	}

	// Case-insensitive and regexp search work; empty/invalid pattern returns ErrBadRequest.
	ciRes, err := client.Search(ctx, wire.SearchRequest{Pattern: "needlesymbol", IgnoreCase: true})
	if err != nil || ciRes.Groups[0].Count == 0 {
		t.Fatalf("case-insensitive search failed: res=%+v err=%v", ciRes, err)
	}
	reRes, err := client.Search(ctx, wire.SearchRequest{Pattern: "Needle[A-Z]ymbol", Regexp: true})
	if err != nil || reRes.Groups[0].Count == 0 {
		t.Fatalf("regexp search failed: res=%+v err=%v", reRes, err)
	}
	if _, err := client.Search(ctx, wire.SearchRequest{Pattern: ""}); !errors.Is(err, wire.ErrBadRequest) {
		t.Fatalf("expected ErrBadRequest for empty pattern, got %v", err)
	}
	if _, err := client.Search(ctx, wire.SearchRequest{Pattern: "[invalid", Regexp: true}); !errors.Is(err, wire.ErrBadRequest) {
		t.Fatalf("expected ErrBadRequest for invalid regexp, got %v", err)
	}

	// 3. Disconnect: Paths and Search fail fast (never hang).
	connMu.Lock()
	_ = srvConn.Close()
	connMu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if client.Status().State == remote.StateReconnecting {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if client.Status().State != remote.StateReconnecting {
		t.Fatalf("expected StateReconnecting, got %v", client.Status().State)
	}

	start := time.Now()
	if _, err := client.Paths(ctx, true); !errors.Is(err, remote.ErrDisconnected) {
		t.Fatalf("expected ErrDisconnected from Paths while disconnected, got %v", err)
	}
	if _, err := client.Search(ctx, wire.SearchRequest{Pattern: "NeedleSymbol"}); !errors.Is(err, remote.ErrDisconnected) {
		t.Fatalf("expected ErrDisconnected from Search while disconnected, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > loadbudget.Budget(500*time.Millisecond) {
		t.Fatalf("disconnected Paths/Search took too long (%v); must fail fast", elapsed)
	}
	close(blockDial)
}

func TestRemotePathsAndSearchNonGitFolder(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "notes.md"), []byte("# Remote Notes\nfindme here\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(server.Options{Root: root, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	dial, stop := startPipeServer(t, srv)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := remote.NewClient(ctx, remote.ClientOptions{Root: root, Dial: dial, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	paths, err := client.Paths(ctx, true)
	if err != nil {
		t.Fatalf("non-git Paths: %v", err)
	}
	if !slices.Contains(paths, "notes.md") {
		t.Fatalf("expected notes.md in non-git Paths, got %v", paths)
	}
	res, err := client.Search(ctx, wire.SearchRequest{Pattern: "findme"})
	if err != nil {
		t.Fatalf("non-git Search: %v", err)
	}
	if res.Layer != wire.LayerIndex || res.Groups[0].Count != 1 {
		t.Fatalf("unexpected non-git Search result: %+v", res)
	}
}

type fakeEditor struct {
	mu       sync.Mutex
	shows    []wire.ShowRequest
	resolves []wire.ResolveRequest
	comments []wire.CommentRequest
}

func (f *fakeEditor) Show(_ context.Context, r wire.ShowRequest) (wire.ViewInfo, error) {
	f.mu.Lock()
	f.shows = append(f.shows, r)
	f.mu.Unlock()
	return wire.ViewInfo{ID: r.ID, Kind: r.Kind, Path: r.Ref.Path, Lines: r.Ref.Lines}, nil
}

func (f *fakeEditor) Resolve(_ context.Context, r wire.ResolveRequest) (wire.Resolution, error) {
	f.mu.Lock()
	f.resolves = append(f.resolves, r)
	f.mu.Unlock()
	items := make([]wire.Resolved, len(r.Refs))
	for i, ref := range r.Refs {
		items[i] = wire.Resolved{Ref: ref, State: wire.Found, Path: ref.Path}
	}
	return wire.Resolution{Items: items}, nil
}

func (f *fakeEditor) Comment(_ context.Context, r wire.CommentRequest) (wire.CommentInfo, error) {
	f.mu.Lock()
	f.comments = append(f.comments, r)
	n := len(f.comments)
	f.mu.Unlock()
	return wire.CommentInfo{ID: "c1", Drafts: n}, nil
}

func (f *fakeEditor) Files(context.Context, wire.FilesRequest) ([]wire.FileResult, error) {
	return nil, wire.ErrUnsupported
}
func (f *fakeEditor) Subscribe(context.Context, wire.SubscribeRequest, func(wire.Event)) (func(), error) {
	return nil, wire.ErrUnsupported
}
func (f *fakeEditor) Ack(context.Context, wire.Ack) error            { return wire.ErrUnsupported }
func (f *fakeEditor) Taken(context.Context, wire.TakenRequest) error { return wire.ErrUnsupported }

func TestRemoteDTRelayAndReconnect(t *testing.T) {
	loadbudget.Watch(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "hello.go"), []byte("package main\n\nfunc HelloRelay() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         root,
		WorkspaceID:  "ws-relay",
		Machine:      "remote-vm",
		PollInterval: 30 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Start ServeDTListener on an in-process wire.Listener.
	dtL := inproc.Listen("dt-relay-test")
	defer dtL.Close()
	go func() { _ = srv.ServeDTListener(ctx, dtL) }()

	dialDT := func(wsID string) (*wire.Client, error) {
		rw, err := dtL.Dial(ctx)
		if err != nil {
			return nil, err
		}
		return wire.NewClient(ctx, rw, wire.Options{
			Peer:      "dt-test",
			Workspace: wire.Workspace{ID: wsID},
		})
	}

	// 1. Mismatched DT_WORKSPACE is refused at handshake.
	if c, err := dialDT("wrong-ws"); !errors.Is(err, wire.ErrWorkspace) {
		if c != nil {
			c.Close()
		}
		t.Fatalf("expected wire.ErrWorkspace on mismatched DT_WORKSPACE, got %v", err)
	}

	dtClient, err := dialDT("ws-relay")
	if err != nil {
		t.Fatalf("dialDT: %v", err)
	}
	defer dtClient.Close()

	// 2. While no workspace peer is connected, dt open fails fast with wire.ErrClosed,
	//    while dt search STILL works locally on the server!
	start := time.Now()
	if _, err := dtClient.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "hello.go"}}); !errors.Is(err, wire.ErrClosed) {
		t.Fatalf("expected wire.ErrClosed when disconnected, got %v", err)
	}
	if time.Since(start) > loadbudget.Budget(500*time.Millisecond) {
		t.Fatalf("dt open while disconnected took too long")
	}
	if _, err := dtClient.Resolve(ctx, wire.ResolveRequest{Refs: []wire.Ref{{Path: "hello.go"}}}); !errors.Is(err, wire.ErrClosed) {
		t.Fatalf("expected wire.ErrClosed from Resolve when disconnected, got %v", err)
	}
	if _, err := dtClient.Comment(ctx, wire.CommentRequest{Ref: wire.Ref{Path: "hello.go", Lines: &wire.LineRange{From: 1, To: 1}}, Body: "hi"}); !errors.Is(err, wire.ErrClosed) {
		t.Fatalf("expected wire.ErrClosed from Comment when disconnected, got %v", err)
	}
	sr, err := dtClient.Search(ctx, wire.SearchRequest{Pattern: "HelloRelay"})
	if err != nil || sr.Layer != wire.LayerIndex || sr.Groups[0].Count != 1 {
		t.Fatalf("expected local dt search to work even without workspace peer, got res=%+v err=%v", sr, err)
	}

	// Unsupported ops return wire.ErrUnsupported cleanly.
	if _, err := dtClient.Refs(ctx, wire.SymbolRequest{Name: "HelloRelay"}); !errors.Is(err, wire.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported for Refs, got %v", err)
	}
	if _, err := dtClient.Def(ctx, wire.SymbolRequest{Name: "HelloRelay"}); !errors.Is(err, wire.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported for Def, got %v", err)
	}

	// 3. Connect workspace peer (initially without SetEditor -> ErrUnsupported).
	var connMu sync.Mutex
	var srvConn net.Conn
	allowReconnect := make(chan struct{})
	var dialCount atomic.Int32

	rc, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: root,
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			n := dialCount.Add(1)
			if n == 2 {
				select {
				case <-allowReconnect:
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
	defer rc.Close()
	if err := rc.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}
	// Ensure server's ServeStream has registered activePeer before dtClient calls Show.
	if _, err := rc.Store().Stat(ctx, "hello.go"); err != nil {
		t.Fatal(err)
	}

	if _, err := dtClient.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "hello.go"}}); !errors.Is(err, wire.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported when no editor registered on Client, got %v", err)
	}

	// 4. Register editor -> Show (relative + raw root + canonical root), Resolve, Comment all relay.
	ed := &fakeEditor{}
	rc.SetEditor(ed)

	for _, tc := range []string{
		"hello.go",
		filepath.Join(root, "hello.go"),
		filepath.Join(srv.Root(), "hello.go"),
	} {
		vi, err := dtClient.Show(ctx, wire.ShowRequest{
			Kind: wire.ShowFile,
			Ref:  wire.Ref{Path: tc, Lines: &wire.LineRange{From: 1, To: 2}},
		})
		if err != nil {
			t.Fatalf("Show(%q): %v", tc, err)
		}
		if vi.Path != "hello.go" {
			t.Fatalf("Show(%q) expected normalized path hello.go, got %q", tc, vi.Path)
		}
	}

	// Out-of-workspace path rejected with wire.ErrOutside.
	if _, err := dtClient.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "../escape.go"}}); !errors.Is(err, wire.ErrOutside) {
		t.Fatalf("expected ErrOutside for Show(../escape.go), got %v", err)
	}
	if _, err := dtClient.Comment(ctx, wire.CommentRequest{Ref: wire.Ref{Path: "../escape.go", Lines: &wire.LineRange{From: 1, To: 1}}, Body: "bad"}); !errors.Is(err, wire.ErrOutside) {
		t.Fatalf("expected ErrOutside for Comment(../escape.go), got %v", err)
	}

	ci, err := dtClient.Comment(ctx, wire.CommentRequest{
		Ref:  wire.Ref{Path: filepath.Join(root, "hello.go"), Lines: &wire.LineRange{From: 3, To: 3}},
		Body: "nice func",
	})
	if err != nil || ci.Drafts != 1 {
		t.Fatalf("Comment: ci=%+v err=%v", ci, err)
	}

	res, err := dtClient.Resolve(ctx, wire.ResolveRequest{
		Refs: []wire.Ref{{Path: filepath.Join(srv.Root(), "hello.go")}},
	})
	if err != nil || len(res.Items) != 1 || res.Items[0].Path != "hello.go" {
		t.Fatalf("Resolve: res=%+v err=%v", res, err)
	}

	// 5. Drop workspace stream -> dt open fails fast with ErrClosed.
	connMu.Lock()
	_ = srvConn.Close()
	connMu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if rc.Status().State == remote.StateReconnecting {
			if _, err := dtClient.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "hello.go"}}); errors.Is(err, wire.ErrClosed) {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	if rc.Status().State != remote.StateReconnecting {
		t.Fatalf("expected client StateReconnecting after workspace drop, got %v", rc.Status().State)
	}
	if _, err := dtClient.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "hello.go"}}); !errors.Is(err, wire.ErrClosed) {
		t.Fatalf("expected ErrClosed after workspace drop, got %v", err)
	}

	// 6. Reconnect workspace stream -> dt open succeeds again without restarting ServeDTListener.
	close(allowReconnect)
	if err := rc.WaitConnected(ctx); err != nil {
		t.Fatalf("WaitConnected after reconnect: %v", err)
	}
	if _, err := rc.Store().Stat(ctx, "hello.go"); err != nil {
		t.Fatalf("Stat after reconnect: %v", err)
	}
	vi, err := dtClient.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "hello.go"}})
	if err != nil || vi.Path != "hello.go" {
		t.Fatalf("Show after reconnect: vi=%+v err=%v", vi, err)
	}
}

func TestRemoteOverlappingReconnectDoesNotClobberActivePeer(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(server.Options{Root: root, WorkspaceID: "ws-overlap", PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Start stream #1.
	c1a, c1b := net.Pipe()
	stream1Done := make(chan struct{})
	go func() {
		defer close(stream1Done)
		_ = srv.ServeStream(ctx, c1b)
	}()
	ed1 := &fakeEditor{}
	rc1, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:         root,
		Dial:         func(context.Context) (io.ReadWriteCloser, error) { return c1a, nil },
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	rc1.SetEditor(ed1)
	if err := rc1.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	// Start stream #2 BEFORE stream #1 exits (overlapping reconnect).
	c2a, c2b := net.Pipe()
	defer c2b.Close()
	go func() { _ = srv.ServeStream(ctx, c2b) }()
	ed2 := &fakeEditor{}
	rc2, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:         root,
		Dial:         func(context.Context) (io.ReadWriteCloser, error) { return c2a, nil },
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rc2.Close()
	rc2.SetEditor(ed2)
	if err := rc2.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	// Now close stream #1 and wait for ServeStream #1 to exit completely.
	_ = rc1.Close()
	_ = c1b.Close()
	select {
	case <-stream1Done:
	case <-time.After(2 * time.Second):
		t.Fatal("ServeStream #1 did not exit")
	}

	// ServeDTConn must still route to stream #2 (not clobbered by #1 exiting).
	dtA, dtB := inproc.Pipe()
	go func() { _ = srv.ServeDTConn(ctx, dtB) }()
	dtClient, err := wire.NewClient(ctx, dtA, wire.Options{
		Peer:      "dt-overlap",
		Workspace: wire.Workspace{ID: "ws-overlap"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer dtClient.Close()

	vi, err := dtClient.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "a.go"}})
	if err != nil || vi.Path != "a.go" {
		t.Fatalf("expected Show to succeed over stream #2 after stream #1 exited, got vi=%+v err=%v", vi, err)
	}
	ed2.mu.Lock()
	got2 := len(ed2.shows)
	ed2.mu.Unlock()
	if got2 != 1 {
		t.Fatalf("expected stream #2 editor to receive Show, got %d", got2)
	}
}
