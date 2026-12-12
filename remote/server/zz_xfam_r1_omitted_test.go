package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/wire"
)

func zzSearchRaw(t *testing.T, ctx context.Context, s *Server, pattern string, ovs []remote.DirtyOverlay, has bool, omitted int) wire.LookupResult {
	t.Helper()
	v, err := zzCall(ctx, s, remote.OpIndexSearch, remote.SearchReq{
		SearchRequest: wire.SearchRequest{Pattern: pattern},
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

func zzAtRaw(t *testing.T, ctx context.Context, s *Server, r remote.LookupAtReq) wire.LookupResult {
	t.Helper()
	v, err := zzCall(ctx, s, remote.OpLookupAt, r)
	if err != nil {
		t.Fatalf("at: %v", err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var w remote.LookupWireResult
	if err := json.Unmarshal(b, &w); err != nil {
		t.Fatal(err)
	}
	return w.ToLookupResult()
}

// TestZZXfamR1OmittedModeOffAndRefusalNotStaleOrNoted: omittedStale runs
// unconditionally on any response with Omitted > 0 without checking res.Layer.
//   - In ModeOff (Layer == ""), Search with Omitted > 0 returns Stale=true and
//     appends "N unsaved files not searched (the index reads disk)" even though
//     lookups are off and the index never ran (local returns Stale=false, no note).
//   - In ModeOff Def and ModeIndex At (Layer == "" refusals), Omitted > 0 sets
//     Stale=true on a refusal with no layer and no hits (local: Stale=false).
func TestZZXfamR1OmittedModeOffAndRefusalNotStaleOrNoted(t *testing.T) {
	zzNoGopls(t)
	repo := zzFeedRepo(t, []string{"fa", "fb"})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	t.Run("search_mode_off", func(t *testing.T) {
		s, err := New(Options{
			Root:         repo,
			WorkspaceID:  "ws-zz-off-omit",
			LockDir:      t.TempDir(),
			LookupMode:   front.ModeOff,
			PingInterval: -1,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })

		r := zzSearchRaw(t, ctx, s, "Foo", nil, true, 2)
		if r.Layer != "" || r.Fallback != lookup.NoteLookupsOff {
			t.Fatalf("unexpected ModeOff search baseline: layer=%q fallback=%q", r.Layer, r.Fallback)
		}
		if r.Stale || len(r.Notes) != 0 {
			t.Errorf("ModeOff Search with Omitted=2: Stale=%v Notes=%q; want Stale=false and no notes (lookups are off)", r.Stale, r.Notes)
		}
	})

	t.Run("def_mode_off_and_at_mode_index_refusal", func(t *testing.T) {
		s, err := New(Options{
			Root:         repo,
			WorkspaceID:  "ws-zz-refusal-omit",
			LockDir:      t.TempDir(),
			LookupMode:   front.ModeOff,
			PingInterval: -1,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })

		defOff, err := zzLookup(ctx, s, remote.OpLookupDef, remote.LookupSymbolReq{
			Req:         wire.SymbolRequest{Name: "Foofa"},
			HasOverlays: true,
			Omitted:     2,
		})
		if err != nil {
			t.Fatalf("Def ModeOff: %v", err)
		}
		if defOff.Stale {
			t.Errorf("ModeOff Def with Omitted=2: Stale=true (Layer=%q Fallback=%q Notes=%q); want Stale=false", defOff.Layer, defOff.Fallback, defOff.Notes)
		}

		if _, err := zzCall(ctx, s, remote.OpLookupSetMode, remote.LookupModeReq{Mode: remote.LookupModeIndex}); err != nil {
			t.Fatal(err)
		}
		atIdx := zzAtRaw(t, ctx, s, remote.LookupAtReq{
			Kind:        remote.LookupKindDef,
			Path:        "fa.go",
			Line:        3,
			Col:         6,
			Name:        "Foofa",
			HasOverlays: true,
			Omitted:     2,
		})
		if atIdx.Layer != "" {
			t.Fatalf("unexpected ModeIndex At layer=%q fallback=%q", atIdx.Layer, atIdx.Fallback)
		}
		if atIdx.Stale {
			t.Errorf("ModeIndex At refusal with Omitted=2: Stale=true (Fallback=%q Notes=%q); want Stale=false", atIdx.Fallback, atIdx.Notes)
		}
	})
}

// TestZZXfamR1OmittedDefRefsIndexCountsUnsaved: when all unsaved files are
// omitted (Overlays=nil, Omitted=2, nothing previously fed), Def and Refs
// answered by the index (0 definitions or >1 definitions) have an empty r.Dirty,
// so dirtyIndex emits no "unsaved files not searched" note. omittedStale passes
// search=false for Def/Refs and only appends the note when search==true or an
// existing note was deleted, so the note is missing where local always shows it.
func TestZZXfamR1OmittedDefRefsIndexCountsUnsaved(t *testing.T) {
	zzNoGopls(t)
	repo := zzFeedRepo(t, []string{"fa", "fb"})
	if err := os.WriteFile(filepath.Join(repo, "d1.go"), []byte("package zzfeed\n\nfunc DupSym() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "d2.go"), []byte("package zzfeed\n\nfunc DupSym() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	s, err := New(Options{
		Root:         repo,
		WorkspaceID:  "ws-zz-defrefs-omit",
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeIndex,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	const want = "2 unsaved files not searched (the index reads disk)"
	for _, tc := range []struct {
		label string
		op    string
		name  string
	}{
		{"def_zero", remote.OpLookupDef, "NoSuchSym"},
		{"refs_zero", remote.OpLookupRefs, "NoSuchSym"},
		{"def_multi", remote.OpLookupDef, "DupSym"},
		{"refs_multi", remote.OpLookupRefs, "DupSym"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			res, err := zzLookup(ctx, s, tc.op, remote.LookupSymbolReq{
				Req:         wire.SymbolRequest{Name: tc.name},
				HasOverlays: true,
				Omitted:     2,
			})
			if err != nil {
				t.Fatalf("%s: %v", tc.label, err)
			}
			if res.Layer != wire.LayerIndex {
				t.Fatalf("%s: layer=%q fallback=%q; want index", tc.label, res.Layer, res.Fallback)
			}
			if !slices.Contains(res.Notes, want) {
				t.Errorf("%s with Omitted=2 (Overlays=nil): notes=%q; want %q", tc.label, res.Notes, want)
			}
		})
	}
}

// TestZZXfamR1OmittedNeverFedDefDoesNotTrustDisk: when fb.go is unsaved and
// omitted (Omitted=1) on the first request (never previously fed into f.sent),
// remoteFeed leaves fb.go out of Dirty. Def for Foofb therefore treats fb.go as
// saved and asks gopls on disk (returning ErrOff here with no hits) instead of
// treating omitted unsaved files as possibly dirty.
func TestZZXfamR1OmittedNeverFedDefDoesNotTrustDisk(t *testing.T) {
	zzNoGopls(t)
	repo := zzFeedRepo(t, []string{"fa", "fb"})
	o := &zzFeedOpener{}
	s := zzFeedServer(t, repo, o)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Note: fb.go was NEVER fed in a prior request.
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
		t.Errorf("Def for Foofb with Omitted=1 (never previously fed) treated omitted fb.go as saved and asked gopls on disk (Fallback=%q Notes=%q)",
			res.Fallback, res.Notes)
	}
}

// TestZZXfamR1OmittedCountDeduplicatesAndConfines: omittedStale writes
// sent+omitted using raw len(overlays) rather than the unique confined dirty
// files counted by remoteFeed, overcounting symlink aliases and outside paths.
func TestZZXfamR1OmittedCountDeduplicatesAndConfines(t *testing.T) {
	zzNoGopls(t)
	repo := zzFeedRepo(t, []string{"fa"})
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("CountNeedle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(repo, "a.txt"), filepath.Join(repo, "link.txt")); err != nil {
		t.Fatal(err)
	}

	s, err := New(Options{
		Root:         repo,
		WorkspaceID:  "ws-zz-count-omit",
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeIndex,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// a.txt and link.txt resolve to the same file (1 unique dirty file) + 1 omitted = 2 total.
	// ../outside.txt is outside root (0 dirty files) + 1 omitted = 1 total.
	rDup := zzSearchRaw(t, ctx, s, "CountNeedle", []remote.DirtyOverlay{
		{Path: "a.txt", Rev: 1, Large: true},
		{Path: "link.txt", Rev: 1, Large: true},
	}, true, 1)
	const wantDup = "2 unsaved files not searched (the index reads disk)"
	if !slices.Contains(rDup.Notes, wantDup) {
		t.Errorf("duplicate symlink overlays + Omitted=1: notes=%q; want %q", rDup.Notes, wantDup)
	}

	rOut := zzSearchRaw(t, ctx, s, "CountNeedle", []remote.DirtyOverlay{
		{Path: "../outside.txt", Rev: 1, Large: true},
	}, true, 1)
	const wantOut = "1 unsaved files not searched (the index reads disk)"
	if !slices.Contains(rOut.Notes, wantOut) {
		t.Errorf("outside overlay + Omitted=1: notes=%q; want %q", rOut.Notes, wantOut)
	}
}
