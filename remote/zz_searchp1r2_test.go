package remote_test

// Reviewer tests, round 2 of remote search p1: the server keeps the last
// Dirty map for requests that carry no overlays.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// The person edits a.txt, searches (the server records a.txt dirty), saves
// it (a save sends no lookup request) and the link goes. kgz search on the
// server now answers from the last Dirty map: a.txt Stale and "1 unsaved
// files not searched", for as long as the server runs, though no editor
// holds any unsaved text. Before the branch kgz search read disk when no
// editor was connected; local never names an unsaved file no editor holds.
func TestZZDTSearchAfterClientGoneNamesNoUnsaved(t *testing.T) {
	root := driftRepo(t, map[string]string{"a.txt": "GoneNeedle on disk\n"})
	ctx, srv, client := driftRemote(t, root, front.ModeIndex)
	const edited = "GoneNeedle edited\n"
	clear := client.SetUnsaved(func() []remote.DirtyOverlay {
		return []remote.DirtyOverlay{{Path: "a.txt", Rev: 2, Text: edited}}
	})
	if res, err := client.Search(ctx, wire.SearchRequest{Pattern: "GoneNeedle"}); err != nil || !res.Stale {
		t.Fatalf("the reference does not hold: unsaved a.txt not Stale: %+v %v", res, err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	clear() // saved: nothing unsaved in the editor
	_ = client.Close()

	dtA, dtB := inproc.Pipe()
	go func() { _ = srv.ServeDTConn(ctx, dtB) }()
	dt, err := wire.NewClient(ctx, dtA, wire.Options{Peer: "dt-gone", Workspace: wire.Workspace{ID: driftWS}})
	if err != nil {
		t.Fatal(err)
	}
	defer dt.Close()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		_, err := dt.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "a.txt"}})
		if err != nil && strings.Contains(err.Error(), "not connected") {
			break
		}
	}
	res, err := dt.Search(ctx, wire.SearchRequest{Pattern: "GoneNeedle"})
	if err != nil {
		t.Fatal(err)
	}
	h, ok := driftHit(res, "a.txt")
	if !ok || h.Stale || res.Stale {
		t.Errorf("kgz search with no editor connected: a.txt present %v stale %v, result stale %v, notes %q; want present, nothing stale",
			ok, h.Stale, res.Stale, res.Notes)
	}
}
