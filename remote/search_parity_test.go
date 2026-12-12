package remote_test

import (
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// Search over the client and over kgz (dtBridge) give one answer: mode off
// and back on, and unsaved files (Go or not) marked Stale on both paths.
func TestRemoteSearchClientAndDTAgree(t *testing.T) {
	root := driftRepo(t, map[string]string{
		"a.go":   "package a\n\nfunc ParityNeedle() {}\n",
		"n.txt":  "ParityNeedle in text\n",
		"ok.txt": "ParityNeedle saved\n",
	})
	ctx, srv, client := driftRemote(t, root, front.ModeIndex)
	clear := client.SetUnsaved(func() []remote.DirtyOverlay {
		return []remote.DirtyOverlay{
			{Path: "a.go", Rev: 1, Text: "package a\n\n// edit\nfunc ParityNeedle() {}\n"},
			{Path: "n.txt", Rev: 2, Text: "edited\n"},
		}
	})
	defer clear()
	dtA, dtB := inproc.Pipe()
	go func() { _ = srv.ServeDTConn(ctx, dtB) }()
	dt, err := wire.NewClient(ctx, dtA, wire.Options{Peer: "dt-parity", Workspace: wire.Workspace{ID: driftWS}})
	if err != nil {
		t.Fatal(err)
	}
	defer dt.Close()
	q := wire.SearchRequest{Pattern: "ParityNeedle"}
	const note = "2 unsaved files not searched (the index reads disk)"
	check := func(t *testing.T, res wire.LookupResult, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for path, stale := range map[string]bool{"a.go": true, "n.txt": true, "ok.txt": false} {
			if h, ok := driftHit(res, path); !ok || h.Stale != stale {
				t.Errorf("%s: present %v, stale %v; want stale %v", path, ok, h.Stale, stale)
			}
		}
		if !res.Stale || !slices.Contains(res.Notes, note) {
			t.Errorf("result stale %v, notes %q; want true, %q", res.Stale, res.Notes, note)
		}
	}
	both := func(t *testing.T) {
		t.Run("client", func(t *testing.T) { r, err := client.Search(ctx, q); check(t, r, err) })
		t.Run("dt", func(t *testing.T) { r, err := dt.Search(ctx, q); check(t, r, err) })
	}
	both(t)
	if err := client.SetLookupMode(ctx, remote.LookupModeOff); err != nil {
		t.Fatal(err)
	}
	if r, err := client.Search(ctx, q); err != nil || len(driftHits(r)) != 0 {
		t.Fatalf("mode off: %d hits, %v", len(driftHits(r)), err)
	}
	if err := client.SetLookupMode(ctx, remote.LookupModeIndex); err != nil {
		t.Fatal(err)
	}
	t.Run("back on", both)
}
