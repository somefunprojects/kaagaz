package remote_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
)

// TestZZXfamR2SetLookupModeLateReplyOverwritesNewerMode: SetLookupMode now
// writes c.lookupMode after peer.Call returns, with no ordering against newer
// calls. When an earlier SetLookupMode("off") finishes after a newer
// SetLookupMode("index") (the server applied "off" then "index", so the server
// is in ModeIndex), the late reply overwrites c.lookupMode back to "off":
//   - On the live connection, gatherOverlays sees LookupModeOff and stops
//     sending unsaved overlays (HasOverlays=false), so Search on the ModeIndex
//     server misses unsaved files (Stale=false) and claims edits are unknown.
//   - On reconnect, syncLookupState flips the server back to ModeOff.
func TestZZXfamR2SetLookupModeLateReplyOverwritesNewerMode(t *testing.T) {
	root := driftRepo(t, map[string]string{
		"go.mod": "module example.com/moderace\n\ngo 1.21\n",
		"a.txt":  "ModeRaceNeedle on disk\n",
	})
	srv1, err := server.New(server.Options{
		Root:         root,
		WorkspaceID:  "ws-mode-race",
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeGopls,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv1.Close() })

	srv2, err := server.New(server.Options{
		Root:         root,
		WorkspaceID:  "ws-mode-race",
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeGopls,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv2.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Proxy the first connection to srv1 via a real client-server pipe so
	// every RPC runs through srv1, while delaying only the reply of the first
	// OpLookupSetMode("off") until after OpLookupSetMode("index") has replied.
	b1, b2 := net.Pipe()
	go func() { _ = srv1.ServeStream(ctx, b2) }()
	backend, err := wire.NewPeer(ctx, b1, zzFeedPeerHandler(func(context.Context, *wire.Request) (any, error) {
		return nil, wire.Errorf(wire.CodeUnsupported, "unused")
	}), wire.PeerOptions{
		Peer:         "proxy-backend",
		Workspace:    wire.Workspace{ID: "ws-mode-race"},
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = backend.Close() })

	offApplied := make(chan struct{})
	releaseOff := make(chan struct{})
	var dials atomic.Int32
	var firstPeer atomic.Pointer[wire.Peer]

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:      "/remote/moderace",
		Workspace: wire.Workspace{ID: "ws-mode-race"},
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			n := dials.Add(1)
			c1, c2 := net.Pipe()
			if n == 1 {
				go func() {
					sp, err := wire.NewPeer(dctx, c2, zzFeedPeerHandler(func(rctx context.Context, req *wire.Request) (any, error) {
						var raw json.RawMessage
						if err := backend.Call(rctx, req.Op, json.RawMessage(req.Args), &raw); err != nil {
							return nil, err
						}
						if req.Op == remote.OpLookupSetMode {
							var mr remote.LookupModeReq
							if json.Unmarshal(req.Args, &mr) == nil && mr.Mode == remote.LookupModeOff {
								close(offApplied)
								<-releaseOff
							}
						}
						return raw, nil
					}), wire.PeerOptions{
						Peer:         "proxy-server",
						Workspace:    wire.Workspace{ID: "ws-mode-race"},
						PingInterval: -1,
					})
					if err != nil {
						_ = c2.Close()
						return
					}
					firstPeer.Store(sp)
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

	clear := client.SetUnsaved(func() []remote.DirtyOverlay {
		return []remote.DirtyOverlay{{Path: "a.txt", Rev: 2, Text: "edited a\n"}}
	})
	defer clear()

	// 1. Start SetLookupMode("off"); server applies "off", then proxy holds its reply.
	offDone := make(chan error, 1)
	go func() {
		offDone <- client.SetLookupMode(ctx, remote.LookupModeOff)
	}()
	select {
	case <-offApplied:
	case <-ctx.Done():
		t.Fatal("SetLookupMode(off) never reached server")
	}

	// 2. Newer SetLookupMode("index") runs and completes: server is now ModeIndex.
	if err := client.SetLookupMode(ctx, remote.LookupModeIndex); err != nil {
		t.Fatalf("SetLookupMode(index): %v", err)
	}

	// 3. Delayed reply of the earlier SetLookupMode("off") arrives.
	close(releaseOff)
	if err := <-offDone; err != nil {
		t.Fatalf("SetLookupMode(off): %v", err)
	}

	// Live connection: server is ModeIndex, so Search must still send overlays
	// and mark unsaved a.txt Stale with "1 unsaved files not searched".
	res, err := client.Search(ctx, wire.SearchRequest{Pattern: "ModeRaceNeedle"})
	if err != nil {
		t.Fatalf("Search on live connection: %v", err)
	}
	const wantNote = "1 unsaved files not searched (the index reads disk)"
	if h, ok := driftHit(res, "a.txt"); !ok || !h.Stale || !res.Stale || !slices.Contains(res.Notes, wantNote) {
		t.Errorf("live Search after late SetLookupMode(off) reply: present=%v hitStale=%v resStale=%v notes=%q; want Stale=true and %q",
			ok, h.Stale, res.Stale, res.Notes, wantNote)
	}

	// Reconnect: srv2 must receive ModeIndex (the newer mode), not ModeOff.
	if sp := firstPeer.Load(); sp != nil {
		_ = sp.Close()
	}
	deadline := time.Now().Add(5 * time.Second)
	for (dials.Load() < 2 || client.Status().State != remote.StateConnected) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if dials.Load() < 2 || client.Status().State != remote.StateConnected {
		t.Fatalf("did not reconnect to srv2: dials=%d state=%v", dials.Load(), client.Status().State)
	}

	after, err := client.Search(ctx, wire.SearchRequest{Pattern: "ModeRaceNeedle"})
	if err != nil {
		t.Fatalf("Search after reconnect: %v", err)
	}
	if after.Fallback == lookup.NoteLookupsOff || after.Layer != wire.LayerIndex {
		t.Errorf("Search after reconnect: layer=%q fallback=%q; want index (late SetLookupMode(off) reply overwrote newer ModeIndex)",
			after.Layer, after.Fallback)
	}
}

// TestZZXfamR2SetLookupModeServerCodeClosedRefusal: SetLookupMode checks
// errors.Is(err, wire.ErrClosed) without verifying that the peer actually
// dropped. When a live server refuses OpLookupSetMode with wire.CodeClosed
// (e.g. server-side context cancellation/deadline mapped by wire.asError, or a
// closed lookup subsystem on an open stream), the connection stays up and the
// server keeps ModeIndex, yet Client overwrites c.lookupMode to LookupModeOff
// and stops sending unsaved overlays on subsequent requests.
func TestZZXfamR2SetLookupModeServerCodeClosedRefusal(t *testing.T) {
	root := driftRepo(t, map[string]string{
		"a.txt": "ClosedRefusalNeedle on disk\n",
	})
	srv, err := server.New(server.Options{
		Root:         root,
		WorkspaceID:  "ws-closed-refusal",
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeIndex,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	b1, b2 := net.Pipe()
	go func() { _ = srv.ServeStream(ctx, b2) }()
	backend, err := wire.NewPeer(ctx, b1, zzFeedPeerHandler(func(context.Context, *wire.Request) (any, error) {
		return nil, wire.Errorf(wire.CodeUnsupported, "unused")
	}), wire.PeerOptions{
		Peer:         "closed-refusal-backend",
		Workspace:    wire.Workspace{ID: "ws-closed-refusal"},
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = backend.Close() })

	client, _ := zzFakeServerClient(t, ctx, "ws-closed-refusal", wire.MaxFrame, func(rctx context.Context, req *wire.Request) (any, error) {
		if req.Op == remote.OpLookupSetMode {
			// Server refuses with CodeClosed while the connection remains open.
			return nil, wire.Errorf(wire.CodeClosed, "lookup mode change cancelled on server")
		}
		var raw json.RawMessage
		if err := backend.Call(rctx, req.Op, json.RawMessage(req.Args), &raw); err != nil {
			return nil, err
		}
		return raw, nil
	})

	clear := client.SetUnsaved(func() []remote.DirtyOverlay {
		return []remote.DirtyOverlay{{Path: "a.txt", Rev: 2, Text: "edited\n"}}
	})
	defer clear()

	if err := client.SetLookupMode(ctx, remote.LookupModeOff); err == nil {
		t.Fatal("SetLookupMode unexpectedly succeeded on server CodeClosed refusal")
	}
	if st := client.Status().State; st != remote.StateConnected {
		t.Fatalf("link did not stay connected: state=%v", st)
	}

	res, err := client.Search(ctx, wire.SearchRequest{Pattern: "ClosedRefusalNeedle"})
	if err != nil {
		t.Fatalf("Search after server CodeClosed refusal: %v", err)
	}
	if h, ok := driftHit(res, "a.txt"); !ok || !h.Stale || !res.Stale {
		t.Errorf("Search after server CodeClosed refusal of SetLookupMode(off): present=%v hitStale=%v resStale=%v notes=%q; want Stale=true (server stayed in ModeIndex on the live link)",
			ok, h.Stale, res.Stale, res.Notes)
	}
}
