package front

// Review tests for hover send on a rest (cfc6703bd).
//
// Findings covered:
//  - TestZZRevHoverSendOverlayDuringLoadWalkStorm (BIG, MADE): while gopls is
//    loading and another editor (or a leftover overlay) holds an overlay in
//    f.ov, leg 1 returns "gopls loading" before checking len(f.ov) > 0, leg 2
//    walks the tree and send immediately refuses "unsaved buffer", causing a
//    full tree walk on every rest.

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// TestZZRevHoverSendOverlayDuringLoadWalkStorm proves a walk storm during a
// gopls load: while gopls is loading and another editor holds an overlay on
// the same worktree, every hover rest in editor 1 (which has no unsaved
// buffers of its own) walks the entire worktree before send refuses "unsaved
// buffer".
func TestZZRevHoverSendOverlayDuringLoadWalkStorm(t *testing.T) {
	fk, root := newFake(t), newRepo(t)
	fk.set("hover.json", hoverJSON)
	fk.set("def.json", defJSON(root, 2, 5))
	fr := newHooked(t, fk.options())
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	seenA := snap.Files["a.go"]
	h1 := fr.Handle(root, ModeGopls, nil)
	h2 := fr.Handle(root, ModeGopls, nil)
	svc1 := lookup.New(ws, h1)

	// Hold the initial load so gopls stays in StatusLoading.
	fk.set("hold", "")
	first := make(chan error, 1)
	go func() {
		_, err := svc1.Lookup(context.Background(), lookup.Request{Kind: lookup.KindDef, Pos: &lookup.Pos{Path: "a.go", Line: 5, Col: 9}})
		first <- err
	}()
	waitStatus(t, h1, StatusLoading)

	// Editor 2 opens an unsaved Go buffer on the same worktree.
	bPath := filepath.Join(root, "b.go")
	if err := h2.Open(bPath, 1, "package a\n\nvar B = 1\n"); err != nil {
		t.Fatal(err)
	}

	walks0 := ws.Stats().Refreshes
	for i := range 5 {
		text, why, err := svc1.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
			Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
			Seen: seenA,
		})
		if err != nil || text != "" || why != "gopls loading" {
			t.Fatalf("rest %d: got text=%q why=%q err=%v, want silent %q", i, text, why, err, "gopls loading")
		}
	}
	walks := ws.Stats().Refreshes - walks0
	fk.unset("hold")
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if walks != 0 {
		t.Fatalf("BIG (walk storm during load with overlay): 5 rests during StatusLoading with another handle's overlay did %d walks (want 0)", walks)
	}
}
