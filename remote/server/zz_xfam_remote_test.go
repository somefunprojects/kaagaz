package server

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/wire"
)

// TestZZXfamOmittedOverlaysMarkStaleAndCountAll: when the client omits some or
// all unsaved overlays because they did not fit MaxFrame (Omitted > 0), the
// server currently only increments NoteUnfed and leaves omitted files out of
// Dirty:
//   - Search with all overlays omitted returns Stale=false, Stale=false hits,
//     and no "N unsaved files not searched" note.
//   - Search with partial overlays omitted undercounts "unsaved files not
//     searched" and returns Stale=false for hits in the omitted unsaved file.
//   - Def for a symbol in an omitted unsaved file closes its fed overlay and
//     asks gopls on disk instead of treating the file as dirty / unknown.
func TestZZXfamOmittedOverlaysMarkStaleAndCountAll(t *testing.T) {
	zzNoGopls(t)
	repo := zzFeedRepo(t, []string{"fa", "fb"})
	o := &zzFeedOpener{}
	s := zzFeedServer(t, repo, o)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	search := func(ovs []remote.DirtyOverlay, has bool, omitted int) wire.LookupResult {
		t.Helper()
		v, err := zzCall(ctx, s, remote.OpIndexSearch, remote.SearchReq{
			SearchRequest: wire.SearchRequest{Pattern: "Foo"},
			Overlays:      ovs,
			HasOverlays:   has,
			Omitted:       omitted,
		})
		if err != nil {
			t.Fatalf("search: %v", err)
		}
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var r wire.LookupResult
		if err := json.Unmarshal(b, &r); err != nil {
			t.Fatal(err)
		}
		return r
	}

	hitOf := func(r wire.LookupResult, path string) (wire.LookupHit, bool) {
		for _, g := range r.Groups {
			for _, h := range g.Hits {
				if h.Path == path {
					return h, true
				}
			}
		}
		return wire.LookupHit{}, false
	}

	t.Run("all_omitted_search", func(t *testing.T) {
		r := search(nil, true, 2)
		if !r.Stale {
			t.Errorf("search with Omitted=2: res.Stale=false; want true (notes=%q)", r.Notes)
		}
		for _, p := range []string{"fa.go", "fb.go"} {
			if h, ok := hitOf(r, p); !ok || !h.Stale {
				t.Errorf("search with Omitted=2: %s present=%v stale=%v; want Stale=true (notes=%q)", p, ok, h.Stale, r.Notes)
			}
		}
		const want = "2 unsaved files not searched (the index reads disk)"
		if !slices.Contains(r.Notes, want) {
			t.Errorf("search with Omitted=2: notes=%q; want %q", r.Notes, want)
		}
	})

	t.Run("partial_omitted_search", func(t *testing.T) {
		stubs := []remote.DirtyOverlay{{Path: "fa.go", Rev: 1, Large: true}}
		r := search(stubs, true, 1) // fa.go as stub, fb.go omitted
		if h, ok := hitOf(r, "fb.go"); !ok || !h.Stale {
			t.Errorf("search with 1 stub + Omitted=1: omitted unsaved fb.go present=%v stale=%v; want Stale=true (notes=%q)", ok, h.Stale, r.Notes)
		}
		const bad = "1 unsaved files not searched (the index reads disk)"
		if slices.Contains(r.Notes, bad) {
			t.Errorf("search with 1 stub + Omitted=1: notes=%q undercounts total unsaved files as 1 instead of 2", r.Notes)
		}
	})

	t.Run("omitted_def_does_not_trust_disk", func(t *testing.T) {
		// First feed fb.go so gopls holds its overlay.
		search(zzOverlay("fb", 3, "package zzfeed\n\n// unsaved\nfunc Foofb() {}\n"), true, 0)
		// Next request omits fb.go (Omitted=1, only fa.go stub fits): server closes
		// fb.go's overlay and forgets it is dirty, so Def for Foofb asks gopls on
		// disk instead of returning a stale/unsaved-unknown index answer.
		res, err := zzLookup(ctx, s, remote.OpLookupDef, remote.LookupSymbolReq{
			Req:         wire.SymbolRequest{Name: "Foofb"},
			Overlays:    []remote.DirtyOverlay{{Path: "fa.go", Rev: 1, Large: true}},
			HasOverlays: true,
			Omitted:     1,
		})
		if err != nil {
			t.Fatalf("Def: %v", err)
		}
		if res.Layer == "" && strings.Contains(res.Fallback, lookup.ErrOff.Error()) {
			t.Errorf("Def for Foofb with Omitted=1 closed fb.go's overlay and tried to ask gopls on disk (Fallback=%q Notes=%q); omitted unsaved file must not be treated as saved",
				res.Fallback, res.Notes)
		}
	})
}
