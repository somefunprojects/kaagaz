package remote_test

import (
	"context"
	"io"
	"net"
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

// TestZZXfamR1RenameUnknownUnsavedEmptyEditsNotRefused: handleLookupRename
// checks `!r.HasOverlays && len(r.Overlays) == 0 && r.Omitted == 0 && len(resp.Files) > 0`
// only after gopls returns edits. When unsaved edits are not known (HasOverlays=false)
// and gopls returns 0 edits on disk, Rename silently succeeds with err==nil instead
// of refusing with "rename refused: the editor's unsaved edits are not known; save or retry".
func TestZZXfamR1RenameUnknownUnsavedEmptyEditsNotRefused(t *testing.T) {
	root := driftRepo(t, map[string]string{
		"go.mod": "module example.com/renempty\n\ngo 1.21\n",
		"a.go":   "package renempty\n\nfunc Foo() {}\n",
	})
	installFakeGopls(t, map[string]any{
		"changes": map[string]any{},
	})

	ctx, _, client := driftRemote(t, root, front.ModeGopls)
	// No SetUnsaved registered -> HasOverlays=false.
	resp, err := client.Rename(ctx, "a.go", 3, 6, "Foo")
	if err == nil {
		t.Fatalf("Rename with HasOverlays=false and 0 disk edits silently succeeded (%+v); want refusal", resp)
	}
}

// TestZZXfamR1SetLookupModeLostOnMidCallDisconnect: SetLookupMode only remembers
// the desired mode when activePeer returns ErrDisconnected or peer.Call succeeds.
// If the connection drops mid-call (peer.Call returns wire.ErrClosed), the
// desired mode is dropped instead of being applied on reconnect (regressing
// editor's behavior and breaking embed.Editor.SetLookupMode, which relies on
// reconnect sync).
func TestZZXfamR1SetLookupModeLostOnMidCallDisconnect(t *testing.T) {
	root := driftRepo(t, map[string]string{
		"go.mod": "module example.com/modeloss\n\ngo 1.21\n",
		"a.go":   "package modeloss\n\nfunc ModeLossNeedle() {}\n",
	})
	srv2, err := server.New(server.Options{
		Root:         root,
		WorkspaceID:  "ws-mode-loss",
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeIndex,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv2.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var dials atomic.Int32
	var mu sync.Mutex
	var firstConn net.Conn

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:      "/remote/modeloss",
		Workspace: wire.Workspace{ID: "ws-mode-loss"},
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			n := dials.Add(1)
			c1, c2 := net.Pipe()
			if n == 1 {
				mu.Lock()
				firstConn = c2
				mu.Unlock()
				go func() {
					sp, err := wire.NewPeer(dctx, c2, zzFeedPeerHandler(func(_ context.Context, req *wire.Request) (any, error) {
						switch req.Op {
						case remote.OpLookupStatus:
							return remote.LookupStatusResp{Status: string(front.StatusOff)}, nil
						case remote.OpLookupSetMode:
							// Drop the link mid-call so peer.Call fails with wire.ErrClosed.
							mu.Lock()
							fc := firstConn
							mu.Unlock()
							_ = fc.Close()
							return nil, wire.ErrClosed
						}
						return nil, wire.Errorf(wire.CodeUnsupported, "unexpected %s", req.Op)
					}), wire.PeerOptions{
						Peer:         "drop-on-setmode",
						Workspace:    wire.Workspace{ID: "ws-mode-loss"},
						PingInterval: -1,
					})
					if err != nil {
						_ = c2.Close()
						return
					}
					<-sp.Done()
				}()
				return c1, nil
			}
			go func() { _ = srv2.ServeStream(dctx, c2) }()
			return c1, nil
		},
		BackoffMin:   20 * time.Millisecond,
		BackoffMax:   50 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })

	if err := client.WaitConnected(ctx); err != nil {
		t.Fatalf("WaitConnected: %v", err)
	}

	if err := client.SetLookupMode(ctx, remote.LookupModeOff); err == nil {
		t.Fatal("SetLookupMode unexpectedly succeeded across link drop")
	}

	// Wait for reconnect to srv2 (whose initial mode is ModeIndex).
	deadline := time.Now().Add(5 * time.Second)
	for (dials.Load() < 2 || client.Status().State != remote.StateConnected) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if dials.Load() < 2 || client.Status().State != remote.StateConnected {
		t.Fatalf("did not reconnect to srv2: dials=%d state=%v", dials.Load(), client.Status().State)
	}

	res, err := client.Search(ctx, wire.SearchRequest{Pattern: "ModeLossNeedle"})
	if err != nil {
		t.Fatalf("Search after reconnect: %v", err)
	}
	if res.Fallback != lookup.NoteLookupsOff {
		t.Errorf("SetLookupMode(off) dropped on mid-call disconnect was not re-applied on reconnect: layer=%q fallback=%q; want %q",
			res.Layer, res.Fallback, lookup.NoteLookupsOff)
	}
}
