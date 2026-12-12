package remote_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
)

// BIG: remote/lookup.go gatherOverlays stops with `if used+need > budget { break }`
// whenever an earlier unsaved file fills the negotiated MaxFrame budget,
// silently omitting subsequent unsaved files without even emitting a
// Large:true stub. Because MaxOverlayBytes (2 MiB) exceeds the default wire
// MaxFrame (1 MiB), this triggers on default-configured connections:
//   - server remoteFeed.update sees large == 0 (no lookup.NoteUnfed emitted)
//   - dirty["target.go"] is absent, so lookups on target.go violate R67a by
//     reporting Stale:false against disk bytes as if target.go were clean.
func TestZZHuntA3GatherOverlaysDoesNotSilentlyDropDirtyFile(t *testing.T) {
	tmp := t.TempDir()
	realTmp, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(realTmp, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/drop\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "aaa.go"), []byte("package drop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "target.go"), []byte("package drop\n\nfunc Target() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         repo,
		WorkspaceID:  "ws-overlay-drop",
		LookupMode:   front.ModeIndex,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	rc, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:      "/remote/repo",
		Workspace: wire.Workspace{ID: "ws-overlay-drop"},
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
	defer rc.Close()
	if err := rc.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	// Build an unsaved overlay for aaa.go that fits inside the default 1 MiB
	// MaxFrame budget with ~15 bytes to spare — smaller than a DirtyOverlay
	// Large:true stub (~45 bytes) — so gatherOverlays includes aaa.go and then
	// silently drops target.go.
	const queryName = "Target"
	maxFrame := rc.Peer().MaxFrame()
	if maxFrame <= 0 {
		maxFrame = wire.MaxFrame
	}
	// Mirrors remote/lookup.go: Def reserves len(req.Name)+128 plus overlayBaseHeadroom (384).
	budget := maxFrame - (384 + len(queryName) + 128)
	baseOv := remote.DirtyOverlay{Path: "aaa.go", Rev: 1, Text: "package drop\n//"}
	baseJSON, err := json.Marshal(baseOv)
	if err != nil {
		t.Fatal(err)
	}
	// Account for initial "[]" (2 bytes) and leave 15 bytes remaining in budget.
	padLen := budget - 2 - len(baseJSON) - 15
	if padLen <= 0 {
		t.Fatalf("unexpected non-positive padLen=%d for maxFrame=%d", padLen, maxFrame)
	}
	bigOverlay := remote.DirtyOverlay{
		Path: "aaa.go",
		Rev:  1,
		Text: "package drop\n//" + strings.Repeat("x", padLen),
	}
	targetOverlay := remote.DirtyOverlay{
		Path: "target.go",
		Rev:  7,
		Text: "package drop\n\n// unsaved edit\n// shifted line\nfunc Target() {}\n",
	}

	rc.SetUnsaved(func() []remote.DirtyOverlay {
		return []remote.DirtyOverlay{bigOverlay, targetOverlay}
	})

	res, err := rc.Def(ctx, wire.SymbolRequest{Name: queryName})
	if err != nil {
		t.Fatalf("rc.Def: %v", err)
	}

	// Verify we got a hit in target.go from the index.
	var foundTarget bool
	var targetStale bool
	for _, g := range res.Groups {
		for _, h := range g.Hits {
			if h.Path == "target.go" {
				foundTarget = true
				targetStale = h.Stale
			}
		}
	}
	if !foundTarget {
		t.Fatalf("expected index Def hit in target.go, got %+v", res)
	}

	var hasUnfedNote bool
	for _, n := range res.Notes {
		if strings.Contains(n, lookup.NoteUnfed) {
			hasUnfedNote = true
		}
	}
	// R67a: target.go has unsaved edits that were NOT fed to gopls. The hit in
	// target.go must be marked Stale:true (per-hit dirty tracking) or the result
	// must emit NoteUnfed; silently omitting target.go leaves both false.
	if !targetStale && !hasUnfedNote {
		t.Fatalf("unsaved target.go was silently dropped by gatherOverlays: hit in target.go has Stale=false and no NoteUnfed (notes=%v, groups=%+v)", res.Notes, res.Groups)
	}
}
