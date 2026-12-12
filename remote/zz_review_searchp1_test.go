package remote_test

// Reviewer tests for remote search p1: search now carries the client's
// unsaved overlays, so its request size and its notes depend on them.

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// Client.Search reserves len(Pattern)+128 bytes beside the overlays, but a
// pattern's JSON is longer than its bytes when it holds <, > or & (6 bytes
// each), quotes or backslashes. With unsaved text near the frame, the
// request goes over the bound and the search fails outright; before the
// branch (no overlays) and locally it answers.
func TestZZSearchEscapedPatternFitsFrame(t *testing.T) {
	root := driftRepo(t, map[string]string{"a.txt": "<<<< marker\n"})
	ctx, _, client := driftRemote(t, root, front.ModeIndex)
	pattern := strings.Repeat("<", 120)
	const overlayBaseHeadroom = 384 // remote/lookup.go
	budget := wire.MaxFrame - overlayBaseHeadroom - (len(pattern) + 128)
	base, err := json.Marshal(remote.DirtyOverlay{Path: "big.txt", Rev: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, slack := range []int{0, 60, 120} {
		n := budget - 2 - len(base) - len(`,"text":""`) - slack
		text := strings.Repeat("x", n)
		clear := client.SetUnsaved(func() []remote.DirtyOverlay {
			return []remote.DirtyOverlay{{Path: "big.txt", Rev: 1, Text: text}}
		})
		_, err := client.Search(ctx, wire.SearchRequest{Pattern: pattern})
		clear()
		if err != nil {
			t.Errorf("unsaved text %d bytes under the overlay budget: search failed: %v", slack, err)
		}
	}
}

// An unsaved file over ~1 MiB (under workspace.MaxFile, 16 MiB) does not
// fit a frame, so it goes as a Large stub and the server adds NoteUnfed
// ("Go files ... not fed to gopls") to the search answer, here for a text
// file in index mode. Local feeds it and says no such thing.
func TestZZSearchLargeUnsavedNotesLikeLocal(t *testing.T) {
	root := driftRepo(t, map[string]string{"big.txt": "ZZBigNeedle on disk\n"})
	unsaved := "ZZBigNeedle edited\n" + strings.Repeat("y", 1536<<10) + "\n"
	ctx, _, client := driftRemote(t, root, front.ModeIndex)
	snap := buffer.New(rope.FromString(unsaved), buffer.Options{}).Snapshot()
	local := driftLocal(t, ctx, root, "ZZBigNeedle", func() []ui.Unsaved {
		return []ui.Unsaved{{Path: "big.txt", Text: snap}}
	})
	clear := client.SetUnsaved(func() []remote.DirtyOverlay {
		return []remote.DirtyOverlay{{Path: "big.txt", Rev: int64(snap.Rev()), Text: unsaved}}
	})
	defer clear()
	res, err := client.Search(ctx, wire.SearchRequest{Pattern: "ZZBigNeedle"})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range res.Notes {
		if !slices.Contains(local.Notes, n) {
			t.Errorf("remote note %q; local notes %q", n, local.Notes)
		}
	}
	lh, lok := driftHit(local, "big.txt")
	rh, rok := driftHit(res, "big.txt")
	if lok != rok || lh.Stale != rh.Stale || local.Stale != res.Stale {
		t.Errorf("big.txt hit: local present %v stale %v (result %v), remote present %v stale %v (result %v)",
			lok, lh.Stale, local.Stale, rok, rh.Stale, res.Stale)
	}
}
