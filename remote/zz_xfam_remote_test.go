package remote_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// TestZZXfamSearchOmittedOverlaysMarksStaleAndCountsAll: when a search request
// leaves no frame room for overlays (budget <= 2), gatherOverlays drops all
// overlays into Omitted > 0 while keeping HasOverlays = true. On the server,
// remoteFeed leaves Dirty empty and only emits NoteUnfed (which talks of Go
// files and gopls): Search returns Stale=false, hits in unsaved files have
// Stale=false, and "N unsaved files not searched" is missing. Local marks
// every unsaved file Stale and counts all of them.
func TestZZXfamSearchOmittedOverlaysMarksStaleAndCountsAll(t *testing.T) {
	// Escaped '<' is 6 JSON bytes (\u003c), so a ~174 KiB pattern marshals to
	// ~1 MiB - 300 bytes: fits wire.MaxFrame, leaves budget <= 2 in gatherOverlays.
	pattern := strings.Repeat("<", (wire.MaxFrame-300)/6)
	root := driftRepo(t, map[string]string{
		"a.txt": pattern + "\n",
		"b.txt": pattern + "\n",
	})
	ctx, _, client := driftRemote(t, root, front.ModeIndex)
	snapA := buffer.New(rope.FromString("edited a\n"), buffer.Options{}).Snapshot()
	snapB := buffer.New(rope.FromString("edited b\n"), buffer.Options{}).Snapshot()
	local := driftLocal(t, ctx, root, pattern, func() []ui.Unsaved {
		return []ui.Unsaved{
			{Path: "a.txt", Text: snapA},
			{Path: "b.txt", Text: snapB},
		}
	})
	if !local.Stale || len(driftHits(local)) != 2 {
		t.Fatalf("local reference does not hold: stale=%v hits=%d notes=%q", local.Stale, len(driftHits(local)), local.Notes)
	}

	clear := client.SetUnsaved(func() []remote.DirtyOverlay {
		return []remote.DirtyOverlay{
			{Path: "a.txt", Rev: 1, Text: "edited a\n"},
			{Path: "b.txt", Rev: 2, Text: "edited b\n"},
		}
	})
	defer clear()

	res, err := client.Search(ctx, wire.SearchRequest{Pattern: pattern})
	if err != nil {
		t.Fatalf("remote Search: %v", err)
	}
	if len(driftHits(res)) != 2 {
		t.Fatalf("remote Search hits = %d, want 2", len(driftHits(res)))
	}
	for _, path := range []string{"a.txt", "b.txt"} {
		if h, ok := driftHit(res, path); !ok || !h.Stale {
			t.Errorf("omitted unsaved %s: present=%v stale=%v; want present and Stale=true (notes=%q)", path, ok, h.Stale, res.Notes)
		}
	}
	const wantNote = "2 unsaved files not searched (the index reads disk)"
	if !res.Stale || !slices.Contains(res.Notes, wantNote) {
		t.Errorf("remote Search with omitted overlays: stale=%v notes=%q; want stale=true and %q (local notes=%q)",
			res.Stale, res.Notes, wantNote, local.Notes)
	}
}

// TestZZXfamNonGoOverlayStarvesGoOverlay: the server ignores Text for non-Go
// overlays, yet gatherOverlays sends full text for non-Go files and upgrades
// smallest overlays first regardless of file type. With default wire.MaxFrame
// (1 MiB), a 450 KiB unsaved notes.txt consumes the frame budget ahead of a
// 650 KiB unsaved main.go (well under 1 MiB and workspace.MaxFile), downgrading
// main.go to a Large stub: remote Search emits NoteUnfed where local does not,
// and remote Rename is refused as "too large to feed to gopls".
func TestZZXfamNonGoOverlayStarvesGoOverlay(t *testing.T) {
	root := driftRepo(t, map[string]string{
		"go.mod":    "module example.com/starve\n\ngo 1.21\n",
		"main.go":   "package starve\n\nfunc StarveNeedle() {}\n",
		"notes.txt": "StarveNeedle in notes\n",
	})
	txtUnsaved := "StarveNeedle edited\n" + strings.Repeat("t", 450<<10) + "\n"
	goUnsaved := "package starve\n\n// " + strings.Repeat("g", 650<<10) + "\nfunc StarveNeedle() {}\n"

	fileMain := filepath.Join(root, "main.go")
	installFakeGopls(t, map[string]any{
		"changes": map[string]any{
			fileURI(fileMain): []map[string]any{{
				"range":   map[string]any{"start": map[string]any{"line": 3, "character": 5}, "end": map[string]any{"line": 3, "character": 17}},
				"newText": "Renamed",
			}},
		},
	})

	ctx, _, client := driftRemote(t, root, front.ModeGopls)
	snapTxt := buffer.New(rope.FromString(txtUnsaved), buffer.Options{}).Snapshot()
	snapGo := buffer.New(rope.FromString(goUnsaved), buffer.Options{}).Snapshot()
	local := driftLocal(t, ctx, root, "StarveNeedle", func() []ui.Unsaved {
		return []ui.Unsaved{
			{Path: "notes.txt", Text: snapTxt},
			{Path: "main.go", Text: snapGo},
		}
	})
	for _, n := range local.Notes {
		if strings.Contains(n, lookup.NoteUnfed) {
			t.Fatalf("local reference does not hold: unexpected NoteUnfed %q", n)
		}
	}

	clear := client.SetUnsaved(func() []remote.DirtyOverlay {
		return []remote.DirtyOverlay{
			{Path: "notes.txt", Rev: 1, Text: txtUnsaved},
			{Path: "main.go", Rev: 2, Text: goUnsaved},
		}
	})
	defer clear()

	res, err := client.Search(ctx, wire.SearchRequest{Pattern: "StarveNeedle"})
	if err != nil {
		t.Fatalf("remote Search: %v", err)
	}
	for _, n := range res.Notes {
		if strings.Contains(n, lookup.NoteUnfed) {
			t.Errorf("remote Search emitted %q because non-Go notes.txt starved 650 KiB main.go out of the frame (local notes=%q)", n, local.Notes)
		}
	}

	if _, err := client.Rename(ctx, "main.go", 4, 6, "Renamed"); err != nil {
		t.Errorf("remote Rename refused when 650 KiB main.go fits MaxFrame alone (only 450 KiB notes.txt is also unsaved): %v", err)
	}
}

// TestZZXfamFailedSetLookupModeOffKeepsUnsavedOverlays: Client.SetLookupMode
// writes c.lookupMode = LookupModeOff before peer.Call. When SetLookupMode
// fails on an active connection (e.g. caller context canceled), the server
// never leaves ModeIndex/ModeGopls, yet gatherOverlays permanently stops
// reading unsaved buffers (sending HasOverlays=false and Has=false to reverse
// lookup.unsaved) for the rest of the connection.
func TestZZXfamFailedSetLookupModeOffKeepsUnsavedOverlays(t *testing.T) {
	root := driftRepo(t, map[string]string{
		"a.txt": "ModeFailNeedle on disk\n",
	})
	ctx, srv, client := driftRemote(t, root, front.ModeIndex)
	clear := client.SetUnsaved(func() []remote.DirtyOverlay {
		return []remote.DirtyOverlay{{Path: "a.txt", Rev: 2, Text: "edited\n"}}
	})
	defer clear()

	q := wire.SearchRequest{Pattern: "ModeFailNeedle"}
	before, err := client.Search(ctx, q)
	if err != nil || !before.Stale {
		t.Fatalf("baseline search failed: stale=%v err=%v", before.Stale, err)
	}

	canceled, cancelNow := context.WithCancel(ctx)
	cancelNow()
	if err := client.SetLookupMode(canceled, remote.LookupModeOff); err == nil {
		t.Fatal("SetLookupMode with canceled ctx unexpectedly succeeded")
	}

	// Server is still in ModeIndex: Search answers with hits, and must still
	// see a.txt as unsaved (Stale=true) on both Client and dtBridge.
	res, err := client.Search(ctx, q)
	if err != nil {
		t.Fatalf("client.Search after failed SetLookupMode(off): %v", err)
	}
	if h, ok := driftHit(res, "a.txt"); !ok || !h.Stale || !res.Stale {
		t.Errorf("client.Search after failed SetLookupMode(off): present=%v hitStale=%v resStale=%v notes=%q; want Stale=true",
			ok, h.Stale, res.Stale, res.Notes)
	}

	dtA, dtB := inproc.Pipe()
	go func() { _ = srv.ServeDTConn(ctx, dtB) }()
	dt, err := wire.NewClient(ctx, dtA, wire.Options{Peer: "dt-modefail", Workspace: wire.Workspace{ID: driftWS}})
	if err != nil {
		t.Fatal(err)
	}
	defer dt.Close()
	dtRes, err := dt.Search(ctx, q)
	if err != nil {
		t.Fatalf("dt.Search after failed SetLookupMode(off): %v", err)
	}
	if h, ok := driftHit(dtRes, "a.txt"); !ok || !h.Stale || !dtRes.Stale {
		t.Errorf("dt.Search after failed SetLookupMode(off): present=%v hitStale=%v resStale=%v notes=%q; want Stale=true",
			ok, h.Stale, dtRes.Stale, dtRes.Notes)
	}
}

// TestZZXfamRenameRefusesWhenUnsavedUnknown: commit 3808d5e6a promises that a
// request without overlays closes fed overlays and says unsaved edits are not
// known. handleLookupRename ignores noteUnsavedUnknown and LookupRenameResp
// has no Notes field, so Rename without overlays silently closes fed overlays
// and returns disk-based rename edits instead of refusing.
func TestZZXfamRenameRefusesWhenUnsavedUnknown(t *testing.T) {
	root := driftRepo(t, map[string]string{
		"go.mod": "module example.com/renunk\n\ngo 1.21\n",
		"a.go":   "package renunk\n\nfunc Foo() {}\n",
	})
	fileA := filepath.Join(root, "a.go")
	installFakeGopls(t, map[string]any{
		"changes": map[string]any{
			fileURI(fileA): []map[string]any{{
				"range":   map[string]any{"start": map[string]any{"line": 2, "character": 5}, "end": map[string]any{"line": 2, "character": 8}},
				"newText": "Bar",
			}},
		},
	})

	ctx, _, client := driftRemote(t, root, front.ModeGopls)
	// No SetUnsaved registered -> HasOverlays=false (unsaved edits not known).
	resp, err := client.Rename(ctx, "a.go", 3, 6, "Bar")
	if err == nil {
		t.Fatalf("Rename with HasOverlays=false (unsaved edits not known) silently succeeded with disk edits %+v; want refusal", resp)
	}
}
