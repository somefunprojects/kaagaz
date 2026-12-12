package remote_test

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
)

// TestRevPathsAndSearchRespectNegotiatedMaxFrame proves that Server.handlePaths
// and Server.handleSearch hardcode wire.MaxFrame - 1024 instead of bounding
// responses to the peer's negotiated MaxFrame, causing both RPCs to fail with
// CodeInternal ("the answer is larger than a frame") instead of truncating cleanly.
func TestRevPathsAndSearchRespectNegotiatedMaxFrame(t *testing.T) {
	root := t.TempDir()
	// Create enough files/matches to exceed a 4096-byte negotiated frame while
	// staying well below the default 1 MiB wire.MaxFrame.
	for i := range 200 {
		name := fmt.Sprintf("file_%03d_with_a_moderately_long_name.go", i)
		body := fmt.Sprintf("package p\n// FrameBoundNeedle match number %03d with padding text to exceed 4096 bytes\n", i)
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	srv, err := server.New(server.Options{
		Root:         root,
		WorkspaceID:  "ws-small-frame",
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
		Peer:         "small-frame-client",
		MaxFrame:     4096,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()

	if peer.MaxFrame() != 4096 {
		t.Fatalf("expected negotiated MaxFrame=4096, got %d", peer.MaxFrame())
	}

	// 1. index.paths must truncate to fit the negotiated 4096-byte frame and set Short.
	var pathsResp remote.PathsResp
	if err := peer.Call(ctx, remote.OpIndexPaths, remote.PathsReq{Fresh: true}, &pathsResp); err != nil {
		t.Fatalf("index.paths failed instead of truncating to negotiated MaxFrame=4096: %v", err)
	}
	if len(pathsResp.Paths) == 0 || pathsResp.Short == "" {
		t.Fatalf("expected truncated non-empty PathsResp with Short set, got len=%d Short=%q", len(pathsResp.Paths), pathsResp.Short)
	}

	// 2. index.search must truncate to fit the negotiated 4096-byte frame and set Truncated.
	var searchResp wire.LookupResult
	if err := peer.Call(ctx, remote.OpIndexSearch, wire.SearchRequest{Pattern: "FrameBoundNeedle", Limit: 200}, &searchResp); err != nil {
		t.Fatalf("index.search failed instead of truncating to negotiated MaxFrame=4096: %v", err)
	}
	if !searchResp.Truncated {
		t.Fatalf("expected Truncated=true for oversized search result on MaxFrame=4096, got %+v", searchResp)
	}
}
