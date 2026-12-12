package remote_test

// Reviewer tests (host stream, feed handoff): the client's side of what a
// lookup request carries. Each runs the client against either the real
// server or a bare wire.Peer standing in for it with a small negotiated
// MaxFrame.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

type zzFeedPeerHandler func(context.Context, *wire.Request) (any, error)

func (f zzFeedPeerHandler) Handle(ctx context.Context, req *wire.Request) (any, error) {
	return f(ctx, req)
}

// zzFakeServerClient connects a remote.Client to a bare wire.Peer that
// answers with h and negotiates maxFrame; it returns the client and the
// server's end of the link.
func zzFakeServerClient(t *testing.T, ctx context.Context, wsID string, maxFrame int, h zzFeedPeerHandler) (*remote.Client, *wire.Peer) {
	t.Helper()
	spCh := make(chan *wire.Peer, 1)
	done := make(chan struct{})
	rc, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:      "/remote/zzfeed",
		Workspace: wire.Workspace{ID: wsID},
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() {
				defer close(done)
				sp, err := wire.NewPeer(dctx, c2, h, wire.PeerOptions{
					Peer:         "zz-fake-server",
					Workspace:    wire.Workspace{ID: wsID},
					MaxFrame:     maxFrame,
					PingInterval: -1,
				})
				if err != nil {
					_ = c2.Close()
					return
				}
				spCh <- sp
				<-sp.Done()
			}()
			return c1, nil
		},
		PingInterval: -1,
		BackoffMin:   5 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() {
		_ = rc.Close()
		<-done
	})
	if err := rc.WaitConnected(ctx); err != nil {
		t.Fatalf("WaitConnected: %v", err)
	}
	select {
	case sp := <-spCh:
		return rc, sp
	case <-ctx.Done():
		t.Fatal("the fake server's peer never started")
	}
	return nil, nil
}

// zzUnsavedReply asks the client for its unsaved buffers as the server does
// (OpLookupUnsaved) and returns what came back: the raw answer, or the error.
func zzUnsavedReply(ctx context.Context, sp *wire.Peer) string {
	var raw json.RawMessage
	if err := sp.Call(ctx, remote.OpLookupUnsaved, struct{}{}, &raw); err != nil {
		return "error: " + err.Error()
	}
	return string(raw)
}

// TestZZUnsavedReplyCarriesHas: an editor that has no source of unsaved
// buffers (no SetUnsaved) does not know what is unsaved; one whose source
// says "none" knows nothing is. The server must be able to tell the two
// apart from the OpLookupUnsaved answer, and say the first: kgz search then
// says "the editor's unsaved edits are not known". Today both answer the
// same empty LookupUnsavedResp ({}), which the server reads as "nothing
// unsaved", so its answers look current over edits it never saw.
func TestZZUnsavedReplyCarriesHas(t *testing.T) {
	const notKnown = "the editor's unsaved edits are not known"

	t.Run("reply", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		rc, sp := zzFakeServerClient(t, ctx, "ws-zz-has", wire.MaxFrame, func(context.Context, *wire.Request) (any, error) {
			return nil, wire.Errorf(wire.CodeUnsupported, "zz fake server answers nothing")
		})
		unknown := zzUnsavedReply(ctx, sp)
		unset := rc.SetUnsaved(func() []remote.DirtyOverlay { return nil })
		none := zzUnsavedReply(ctx, sp)
		unset()
		if unknown == none {
			t.Fatalf("OpLookupUnsaved answers %q both with no unsaved source and with a source that says nothing is unsaved; the server cannot tell \"not known\" from \"nothing unsaved\"", unknown)
		}
	})

	t.Run("search", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n\nfunc ZZNeedle() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		srv, err := server.New(server.Options{
			Root:         root,
			WorkspaceID:  "ws-zz-has-search",
			LockDir:      t.TempDir(),
			PingInterval: -1,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = srv.Close() })

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		rc, err := remote.NewClient(ctx, remote.ClientOptions{
			Root:      "/remote/zzhas",
			Workspace: wire.Workspace{ID: "ws-zz-has-search"},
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
		t.Cleanup(func() { _ = rc.Close() })
		if err := rc.WaitConnected(ctx); err != nil {
			t.Fatal(err)
		}

		dtL := inproc.Listen("zz-dt-has-search")
		t.Cleanup(func() { _ = dtL.Close() })
		go func() { _ = srv.ServeDTListener(ctx, dtL) }()
		rw, err := dtL.Dial(ctx)
		if err != nil {
			t.Fatal(err)
		}
		dt, err := wire.NewClient(ctx, rw, wire.Options{Peer: "dt-zz-has", Workspace: wire.Workspace{ID: "ws-zz-has-search"}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = dt.Close() })

		says := func(r wire.LookupResult) bool {
			if strings.Contains(r.Fallback, notKnown) {
				return true
			}
			for _, n := range r.Notes {
				if strings.Contains(n, notKnown) {
					return true
				}
			}
			return false
		}

		// The editor has no unsaved source: not known.
		res, err := dt.Search(ctx, wire.SearchRequest{Pattern: "ZZNeedle"})
		if err != nil {
			t.Fatalf("dt search: %v", err)
		}
		if !says(res) {
			t.Fatalf("dt search with an editor that has no unsaved source: Fallback=%q Notes=%q; want %q (it answered as if nothing were unsaved)", res.Fallback, res.Notes, notKnown)
		}

		// Its source says nothing is unsaved: known, and nothing to say.
		unset := rc.SetUnsaved(func() []remote.DirtyOverlay { return nil })
		defer unset()
		res, err = dt.Search(ctx, wire.SearchRequest{Pattern: "ZZNeedle"})
		if err != nil {
			t.Fatalf("dt search: %v", err)
		}
		if says(res) {
			t.Fatalf("dt search with an editor whose source says nothing is unsaved: Notes=%q; want no %q", res.Notes, notKnown)
		}
	})
}

// TestZZAtRenameRefsEscapedFitFrame: At, Rename, Refs and Def reserve room
// in the frame for their path and name by raw byte length, but JSON writes
// each of < & > as < (6 bytes). With a path and a name of 200 such
// characters and enough unsaved buffers to fill the rest, every request must
// still be sent within the negotiated MaxFrame (fewer overlays, or stubs).
// Today the overlays take the room the escaped text needs, and the request
// is refused before it is sent (the frame is over the bound).
func TestZZAtRenameRefsEscapedFitFrame(t *testing.T) {
	const maxFrame = 4096
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var mu sync.Mutex
	got := map[string]int{} // op → bytes of args received
	rc, _ := zzFakeServerClient(t, ctx, "ws-zz-escaped", maxFrame, func(_ context.Context, req *wire.Request) (any, error) {
		switch req.Op {
		case remote.OpLookupAt, remote.OpLookupRefs, remote.OpLookupDef:
			mu.Lock()
			got[req.Op] = len(req.Args)
			mu.Unlock()
			return remote.LookupWireResult{}, nil
		case remote.OpLookupRename:
			mu.Lock()
			got[req.Op] = len(req.Args)
			mu.Unlock()
			return remote.LookupRenameResp{}, nil
		}
		return nil, wire.Errorf(wire.CodeUnsupported, "zz fake server: %s", req.Op)
	})

	esc := strings.Repeat("<&>", 67)[:200] // 200 bytes raw, 1200 in JSON
	overlays := make([]remote.DirtyOverlay, 30)
	for i := range overlays {
		overlays[i] = remote.DirtyOverlay{
			Path: fmt.Sprintf("o%02d.go", i),
			Rev:  int64(i + 1),
			Text: fmt.Sprintf("package o\n\n// unsaved %02d %s\n", i, strings.Repeat("x", 90)),
		}
	}
	rc.SetUnsaved(func() []remote.DirtyOverlay { return overlays })

	check := func(op string, err error) {
		t.Helper()
		if err != nil {
			t.Errorf("%s with a 200-character <&> path/name and unsaved buffers over MaxFrame %d: %v; want it sent within the frame (the escaped text is 6 bytes a character, the reserve counted 1)", op, maxFrame, err)
			return
		}
		mu.Lock()
		n, ok := got[op]
		mu.Unlock()
		if !ok {
			t.Errorf("%s answered without error but the server never received it", op)
		} else if n > maxFrame {
			t.Errorf("%s arrived with %d bytes of args, over MaxFrame %d", op, n, maxFrame)
		}
	}
	_, err := rc.At(ctx, remote.LookupKindDef, esc, 1, 1, esc)
	check(remote.OpLookupAt, err)
	_, err = rc.Rename(ctx, esc, 1, 1, esc)
	check(remote.OpLookupRename, err)
	_, err = rc.Refs(ctx, wire.SymbolRequest{Name: esc})
	check(remote.OpLookupRefs, err)
	_, err = rc.Def(ctx, wire.SymbolRequest{Name: esc})
	check(remote.OpLookupDef, err)
}
