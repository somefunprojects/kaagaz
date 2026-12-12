package remote_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// BIG 1: Watch registered while Client is still connecting (before the first
// connection completes) is never subscribed on the server because connectLoop
// only calls onReconnect when hadConnected is already true.
func TestRevWatchBeforeFirstConnectSubscribed(t *testing.T) {
	root := t.TempDir()
	filePath := filepath.Join(root, "a.txt")
	if err := os.WriteFile(filePath, []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         root,
		PollInterval: 20 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	dialBase, stop := startPipeServer(t, srv)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	gate := make(chan struct{})
	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: root,
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			select {
			case <-gate:
			case <-dctx.Done():
				return nil, dctx.Err()
			}
			return dialBase(dctx)
		},
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	// Register Watch while still in StateConnecting (before first dial completes).
	notified := make(chan filestore.Identity, 4)
	unwatch, err := client.Store().Watch("a.txt", func(id filestore.Identity) {
		select {
		case notified <- id:
		default:
		}
	})
	if err != nil {
		t.Fatalf("Watch before connect failed: %v", err)
	}
	defer unwatch()

	// Allow the first connection to complete.
	close(gate)
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	// Modify the file on the remote server; the watcher registered before
	// first connect must receive an fs.note notification.
	if err := os.WriteFile(filePath, []byte("v2-after-connect\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	select {
	case id := <-notified:
		if !id.Exists {
			t.Fatalf("expected Exists=true in notification, got %+v", id)
		}
	case <-time.After(600 * time.Millisecond):
		t.Fatalf("Watch registered before first connect never received fs.note after connection established")
	}
}

// BIG 2: Server.handleUnsubscribe calls confine(r.Path), which resolves
// symlinks. If a watched symlink is retargeted outside Root before the client
// unsubscribes, OpFSUnsubscribe fails with wire.ErrOutside and leaks the
// server's poller goroutine for the lifetime of the stream.
func TestRevUnsubscribeAfterSymlinkRetargetedOutside(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	insideTarget := filepath.Join(root, "target.txt")
	outsideTarget := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(insideTarget, []byte("inside-v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsideTarget, []byte("secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(root, "link.txt")
	if err := os.Symlink(insideTarget, linkPath); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         root,
		PollInterval: 20 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	dial, stop := startPipeServer(t, srv)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:         root,
		Dial:         dial,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	// Subscribe while link.txt points inside Root.
	var subResp remote.SubscribeResp
	if err := client.Peer().Call(ctx, remote.OpFSSubscribe, remote.SubscribeReq{Path: "link.txt"}, &subResp); err != nil {
		t.Fatalf("OpFSSubscribe failed: %v", err)
	}

	// Retarget symlink outside Root.
	if err := os.Remove(linkPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideTarget, linkPath); err != nil {
		t.Fatal(err)
	}

	// Unsubscribing must still succeed and tear down the server poller.
	var unsubResp remote.UnsubscribeResp
	if err := client.Peer().Call(ctx, remote.OpFSUnsubscribe, remote.UnsubscribeReq{Path: "link.txt"}, &unsubResp); err != nil {
		t.Fatalf("OpFSUnsubscribe failed after symlink retargeted outside Root (leaks server poller): %v", err)
	}
}

// BIG 3: resolveWatchTarget lexically cleans relative symlink targets via
// filepath.Join before resolving intermediate symlinks. A dangling symlink
// "escape -> inner/../secret.txt" where "inner -> /outside/sub" lexically
// collapses "inner/.." to "<root>/secret.txt" and bypasses wire.ErrOutside.
func TestRevSymlinkDotDotThroughSymlinkDirEscapesConfinement(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	outsideSub := filepath.Join(outside, "sub")
	if err := os.Mkdir(outsideSub, 0o755); err != nil {
		t.Fatal(err)
	}
	// inner -> /outside/sub
	if err := os.Symlink(outsideSub, filepath.Join(root, "inner")); err != nil {
		t.Fatal(err)
	}
	// escape -> inner/../secret.txt (points to /outside/secret.txt, which does not exist yet)
	if err := os.Symlink("inner/../secret.txt", filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         root,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	dial, stop := startPipeServer(t, srv)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:         root,
		Dial:         dial,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err := client.Store().Stat(ctx, "escape"); !errors.Is(err, wire.ErrOutside) {
		t.Fatalf("Stat on dangling symlink escaping via inner/../secret.txt: got err=%v, want wire.ErrOutside", err)
	}
	if _, _, err := client.Store().Read(ctx, "escape"); !errors.Is(err, wire.ErrOutside) {
		t.Fatalf("Read on dangling symlink escaping via inner/../secret.txt: got err=%v, want wire.ErrOutside", err)
	}
}

// BIG 4: On case-insensitive filesystems (macOS APFS), Server.confine and
// withinDir use case-sensitive filepath.Rel after filepath.EvalSymlinks
// (which does not canonicalize case on macOS), falsely rejecting valid
// case-folded paths and symlinks inside Root with wire.ErrOutside.
func TestRevAPFSCaseFoldedPathsAndSymlinksInConfinement(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "MyMixedCaseRepo")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(root, "Hello.go")
	if err := os.WriteFile(filePath, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Only run when the underlying filesystem is actually case-insensitive (e.g. macOS APFS).
	lowerRoot := filepath.Join(base, "mymixedcaserepo")
	if _, err := os.Stat(filepath.Join(lowerRoot, "hello.go")); err != nil {
		t.Skip("filesystem is case-sensitive")
	}

	canonRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	canonLowerRoot := filepath.Join(filepath.Dir(canonRoot), "mymixedcaserepo")

	// Symlink inside Root pointing to a case-folded absolute spelling of Hello.go inside the same Root.
	if err := os.Symlink(filepath.Join(canonLowerRoot, "hello.go"), filepath.Join(root, "link.go")); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         root,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	dial, stop := startPipeServer(t, srv)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:         root,
		Dial:         dial,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	// 1. Reading through the case-folded in-root symlink must succeed.
	data, id, err := client.Store().Read(ctx, "link.go")
	if err != nil {
		t.Fatalf("Read on APFS case-folded in-root symlink failed: %v", err)
	}
	if !id.Exists || string(data) != "package main\n" {
		t.Fatalf("unexpected Read result: exists=%v data=%q", id.Exists, data)
	}

	// 2. Direct absolute path with case-folded root spelling must succeed.
	var statResp remote.StatResp
	if err := client.Peer().Call(ctx, remote.OpFSStat, remote.PathReq{
		Path: filepath.Join(canonLowerRoot, "hello.go"),
	}, &statResp); err != nil {
		t.Fatalf("OpFSStat with APFS case-folded absolute root failed: %v", err)
	}
}

// BIG 5: remoteStore.Read never verifies inline payload bytes against
// resp.Identity.Hash, and WireIdentity.ToIdentity leaves Hashed=true with an
// all-zero Hash when Hash is malformed hex. Corrupted inline reads silently
// succeed with a bogus hash.
func TestRevReadRejectsCorruptedAndMalformedHash(t *testing.T) {
	root := t.TempDir()
	srv, err := server.New(server.Options{
		Root:         root,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}

	wrongSum := sha256.Sum256([]byte("completely different bytes"))
	srv.Register(remote.OpFSRead, func(_ context.Context, req *wire.Request) (any, error) {
		var r remote.PathReq
		if err := req.Decode(&r); err != nil {
			return nil, err
		}
		if strings.HasSuffix(r.Path, "malformed.go") {
			return remote.ReadResp{
				Identity: remote.WireIdentity{
					Exists: true,
					Size:   5,
					Hashed: true,
					Hash:   "not-valid-hex",
					Kind:   uint8(filestore.Regular),
				},
				Data: []byte("hello"),
			}, nil
		}
		return remote.ReadResp{
			Identity: remote.WireIdentity{
				Exists: true,
				Size:   5,
				Hashed: true,
				Hash:   hex.EncodeToString(wrongSum[:]),
				Kind:   uint8(filestore.Regular),
			},
			Data: []byte("hello"),
		}, nil
	})

	dial, stop := startPipeServer(t, srv)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:         root,
		Dial:         dial,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	if data, id, err := client.Store().Read(ctx, "corrupt.go"); err == nil {
		t.Fatalf("Read accepted mismatched SHA-256 hash without error: data=%q hashed=%v hash=%x", data, id.Hashed, id.Hash)
	}
	if data, id, err := client.Store().Read(ctx, "malformed.go"); err == nil {
		t.Fatalf("Read accepted malformed hex hash without error: data=%q hashed=%v hash=%x", data, id.Hashed, id.Hash)
	}
}

// BIG 6: Client.watchPeer calls c.noteHeard(curWall) on every local sleep-check
// timer tick even when no traffic has been received from the remote server,
// causing Status().LastHeard to advance while the remote peer is silent.
func TestRevLastHeardNotAdvancedByLocalTickWithoutServerTraffic(t *testing.T) {
	root := t.TempDir()
	srv, err := server.New(server.Options{
		Root:         root,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var srvConnMu sync.Mutex
	var srvConn net.Conn
	var dials atomic.Int32
	blockReconnect := make(chan struct{})

	t0 := time.Date(2026, 11, 25, 14, 0, 0, 0, time.UTC)
	clk := &mockTwoClock{wall: t0, mono: time.Second}

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: root,
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			if dials.Add(1) > 1 {
				select {
				case <-blockReconnect:
				case <-dctx.Done():
					return nil, dctx.Err()
				}
			}
			c1, c2 := net.Pipe()
			srvConnMu.Lock()
			srvConn = c2
			srvConnMu.Unlock()
			go func() { _ = srv.ServeStream(ctx, c2) }()
			return c1, nil
		},
		Clock:              clk,
		SleepCheckInterval: 15 * time.Millisecond,
		SleepThreshold:     5 * time.Second,
		PingInterval:       -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		close(blockReconnect)
		_ = client.Close()
	}()

	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	// Advance both wall and monotonic clocks together by 2 minutes (normal time
	// passing, no machine sleep, and ZERO traffic from the remote server).
	clk.advance(2*time.Minute, 2*time.Minute)
	time.Sleep(60 * time.Millisecond)

	// Drop the connection and inspect LastHeard.
	srvConnMu.Lock()
	_ = srvConn.Close()
	srvConnMu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if client.Status().State == remote.StateReconnecting {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st := client.Status()
	if st.State != remote.StateReconnecting {
		t.Fatalf("expected StateReconnecting, got %v", st.State)
	}
	if !st.LastHeard.Equal(t0) {
		t.Fatalf("LastHeard advanced to %v on local timer tick despite zero server traffic (want %v)", st.LastHeard, t0)
	}
}
