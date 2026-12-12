package remote_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
)

func makeSubdirGoGitRepo(t *testing.T) (repoDir, subDir string) {
	t.Helper()
	repoDir = t.TempDir()
	runGitLookup(t, repoDir, "init", "-b", "main")
	subDir = filepath.Join(repoDir, "sub")
	secretDir := filepath.Join(repoDir, "secret")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(secretDir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"go.mod": "module example.com/subrepo\n\ngo 1.22\n",
		"secret/secret.go": `package secret

func SecretTarget() int {
	return 99
}
`,
		"sub/app.go": `package sub

import "example.com/subrepo/secret"

func UseSecret() int {
	return secret.SecretTarget()
}
`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(repoDir, filepath.FromSlash(name)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Symlink inside sub/ pointing outside Server.Root (into sibling secret/).
	if err := os.Symlink("../secret/secret.go", filepath.Join(subDir, "escape.go")); err != nil {
		t.Fatal(err)
	}
	runGitLookup(t, repoDir, "add", ".")
	runGitLookup(t, repoDir, "commit", "-m", "initial")
	return repoDir, subDir
}

// BIG 1: Server.handleLookupAt does not confine r.Path inside Server.Root.
// When Server.Root is a subdirectory of a git repo (sub != ""), rooted.At
// joins r.sub+p, so "../secret/secret.go" or an escaping symlink "escape.go"
// resolves to a file outside Server.Root instead of returning wire.ErrOutside.
func TestRevP4LookupAtSubdirConfinementEscape(t *testing.T) {
	_, subDir := makeSubdirGoGitRepo(t)
	srv, err := server.New(server.Options{
		Root:         subDir,
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeIndex,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/remote/sub",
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

	t.Run("dotdot_escape", func(t *testing.T) {
		res, err := client.At(ctx, remote.LookupKindDef, "../secret/secret.go", 3, 6, "SecretTarget")
		if !errors.Is(err, wire.ErrOutside) {
			t.Fatalf("At(../secret/secret.go) = (%+v, %v), want wire.ErrOutside", res, err)
		}
	})

	t.Run("symlink_escape", func(t *testing.T) {
		res, err := client.At(ctx, remote.LookupKindDef, "escape.go", 3, 6, "SecretTarget")
		if !errors.Is(err, wire.ErrOutside) {
			t.Fatalf("At(escape.go -> ../secret/secret.go) = (%+v, %v), want wire.ErrOutside", res, err)
		}
	})
}

// BIG 2: remoteFeed.update only lexically cleans u.Path and then resolves
// symlinks via fileid.Names against the git worktree top instead of confining
// overlays inside Server.Root. A client overlay on a symlink inside Server.Root
// pointing to ../secret/secret.go poisons dirty/overlay state for secret/secret.go
// outside Server.Root.
func TestRevP4OverlaySymlinkEscape(t *testing.T) {
	_, subDir := makeSubdirGoGitRepo(t)
	srv, err := server.New(server.Options{
		Root:         subDir,
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeIndex,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/remote/sub",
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

	clearUnsaved := client.SetUnsaved(func() []remote.DirtyOverlay {
		return []remote.DirtyOverlay{{
			Path: "escape.go",
			Rev:  7,
			Text: "package secret\n// poisoned overlay\n",
		}}
	})
	defer clearUnsaved()

	res, err := client.Def(ctx, wire.SymbolRequest{Name: "SecretTarget"})
	if err != nil {
		t.Fatalf("Client.Def: %v", err)
	}
	for _, g := range res.Groups {
		for _, h := range g.Hits {
			if strings.HasSuffix(h.Path, "secret.go") && h.Stale {
				t.Fatalf("escaping symlink overlay marked file outside Server.Root as Stale: %+v", h)
			}
		}
	}
}

// BIG 3: Client.gatherOverlays does not count Large:true stub bytes against
// the frame budget and uses a 4096-byte headroom that leaves 0 budget on a
// 4096-byte negotiated MaxFrame. With many unsaved buffers, both outgoing
// Client.Def and reverse OpLookupUnsaved fail with wire.ErrTooLarge.
func TestRevP4OverlayFrameBoundAndUnsavedRPC(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var srvPeerMu sync.Mutex
	var srvPeer *wire.Peer
	peerReady := make(chan struct{})
	var peerOnce sync.Once

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/remote/smallframe",
		Dial: func(context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() {
				p, err := wire.NewPeer(ctx, c2, wire.PeerHandlerFunc(func(_ context.Context, req *wire.Request) (any, error) {
					switch req.Op {
					case remote.OpLookupDef:
						return remote.FromLookupResult(wire.LookupResult{Layer: wire.LayerIndex}), nil
					default:
						return nil, wire.Errorf(wire.CodeUnsupported, "unsupported %s", req.Op)
					}
				}), wire.PeerOptions{
					Peer:         "small-frame-server",
					MaxFrame:     4096,
					PingInterval: -1,
				})
				if err != nil {
					_ = c2.Close()
					return
				}
				srvPeerMu.Lock()
				srvPeer = p
				srvPeerMu.Unlock()
				peerOnce.Do(func() { close(peerReady) })
				<-p.Done()
			}()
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
	<-peerReady

	many := make([]remote.DirtyOverlay, 120)
	for i := range many {
		many[i] = remote.DirtyOverlay{
			Path: fmt.Sprintf("pkg/sub/unsaved_file_%03d.go", i),
			Rev:  int64(i + 1),
			Text: "package sub\n// dirty\n",
		}
	}
	clearUnsaved := client.SetUnsaved(func() []remote.DirtyOverlay { return many })
	defer clearUnsaved()

	t.Run("outgoing_def_fits_maxframe", func(t *testing.T) {
		if _, err := client.Def(ctx, wire.SymbolRequest{Name: "Foo"}); err != nil {
			t.Fatalf("Client.Def with 120 overlays over 4096-byte frame failed: %v", err)
		}
	})

	t.Run("reverse_unsaved_fits_maxframe", func(t *testing.T) {
		srvPeerMu.Lock()
		p := srvPeer
		srvPeerMu.Unlock()
		var resp remote.LookupUnsavedResp
		if err := p.Call(ctx, remote.OpLookupUnsaved, struct{}{}, &resp); err != nil {
			t.Fatalf("OpLookupUnsaved with 120 overlays over 4096-byte frame failed: %v", err)
		}
	})
}

type hookWallClock struct {
	base    time.Time
	onWall  func()
	monoRef time.Time
}

func (c *hookWallClock) WallNow() time.Time {
	if c.onWall != nil {
		c.onWall()
	}
	return time.Now().Round(0)
}

func (c *hookWallClock) MonoNow() time.Duration {
	return time.Since(c.monoRef)
}

func (c *hookWallClock) NewTimer(d time.Duration) wire.PeerTimer {
	return hookTimer{time.NewTimer(d)}
}

type hookTimer struct{ t *time.Timer }

func (h hookTimer) C() <-chan time.Time { return h.t.C }
func (h hookTimer) Stop() bool          { return h.t.Stop() }

// BIG 4: Client.connectLoop calls applyLookupMode(peer) BEFORE installing
// c.peer = peer and never re-applies it afterwards (unlike subscribeWatches).
// A SetLookupMode called during that window returns ErrDisconnected and is
// silently lost on the newly established connection.
func TestRevP4SetLookupModeLostInConnectWindow(t *testing.T) {
	repo := makeGoGitRepo(t)
	srv, err := server.New(server.Options{
		Root:         repo,
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeIndex,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var connMu sync.Mutex
	var activeSrvConn net.Conn
	var dials atomic.Int32
	var injectOnce atomic.Bool
	var clientRef atomic.Pointer[remote.Client]

	clk := &hookWallClock{
		base:    time.Now(),
		monoRef: time.Now(),
	}
	clk.onWall = func() {
		// Trigger SetLookupMode("off") right after applyLookupMode(peer) and
		// before c.peer = peer on the reconnect dial.
		if dials.Load() >= 2 && injectOnce.CompareAndSwap(false, true) {
			if c := clientRef.Load(); c != nil {
				_ = c.SetLookupMode(ctx, remote.LookupModeOff)
			}
		}
	}

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/remote/window",
		Dial: func(context.Context) (io.ReadWriteCloser, error) {
			dials.Add(1)
			c1, c2 := net.Pipe()
			connMu.Lock()
			activeSrvConn = c2
			connMu.Unlock()
			go func() { _ = srv.ServeStream(ctx, c2) }()
			return c1, nil
		},
		Clock:        clk,
		BackoffMin:   20 * time.Millisecond,
		BackoffMax:   50 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	clientRef.Store(client)
	defer client.Close()
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	// Force disconnect and reconnect.
	connMu.Lock()
	_ = activeSrvConn.Close()
	connMu.Unlock()

	deadline := time.Now().Add(5 * time.Second)
	for (dials.Load() < 2 || client.Status().State != remote.StateConnected) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !injectOnce.Load() || client.Status().State != remote.StateConnected {
		t.Fatalf("reconnect setup failed: injected=%v state=%v", injectOnce.Load(), client.Status().State)
	}

	res, err := client.Def(ctx, wire.SymbolRequest{Name: "ComputeAnswer"})
	if err != nil {
		t.Fatalf("Client.Def after reconnect: %v", err)
	}
	if res.Fallback != lookup.NoteLookupsOff {
		t.Fatalf("SetLookupMode(off) during connect window was lost: got layer=%q fallback=%q, want %q", res.Layer, res.Fallback, lookup.NoteLookupsOff)
	}
}

// BIG 5: Client.SetLookupMode records invalid mode strings into c.lookupMode
// before validation/RPC succeeds, clobbering the previously remembered valid
// mode on subsequent reconnects.
func TestRevP4SetLookupModeInvalidClobbersRememberedMode(t *testing.T) {
	repo := makeGoGitRepo(t)
	srv, err := server.New(server.Options{
		Root:         repo,
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeIndex,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	srv2, err := server.New(server.Options{
		Root:         repo,
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeIndex,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv2.Close()

	var connMu sync.Mutex
	var activeSrvConn net.Conn
	var dials atomic.Int32

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/remote/invalidmode",
		Dial: func(context.Context) (io.ReadWriteCloser, error) {
			n := dials.Add(1)
			c1, c2 := net.Pipe()
			connMu.Lock()
			activeSrvConn = c2
			connMu.Unlock()
			target := srv
			if n >= 2 {
				target = srv2
			}
			go func() { _ = target.ServeStream(ctx, c2) }()
			return c1, nil
		},
		BackoffMin:   20 * time.Millisecond,
		BackoffMax:   50 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	if err := client.SetLookupMode(ctx, remote.LookupModeOff); err != nil {
		t.Fatalf("SetLookupMode(off): %v", err)
	}
	if err := client.SetLookupMode(ctx, "bogus"); !errors.Is(err, wire.ErrBadRequest) {
		t.Fatalf("SetLookupMode(bogus) err = %v, want wire.ErrBadRequest", err)
	}

	// Reconnect to fresh srv2 (initial mode Index): the client must re-apply
	// the last valid mode ("off"), not the rejected "bogus".
	connMu.Lock()
	_ = activeSrvConn.Close()
	connMu.Unlock()

	deadline := time.Now().Add(5 * time.Second)
	for (dials.Load() < 2 || client.Status().State != remote.StateConnected) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if dials.Load() < 2 || client.Status().State != remote.StateConnected {
		t.Fatalf("expected reconnect to srv2, dials=%d state=%v", dials.Load(), client.Status().State)
	}

	res, err := client.Def(ctx, wire.SymbolRequest{Name: "ComputeAnswer"})
	if err != nil {
		t.Fatalf("Client.Def after reconnect: %v", err)
	}
	if res.Fallback != lookup.NoteLookupsOff {
		t.Fatalf("invalid SetLookupMode(bogus) clobbered remembered mode off: got layer=%q fallback=%q, want %q", res.Layer, res.Fallback, lookup.NoteLookupsOff)
	}
}
