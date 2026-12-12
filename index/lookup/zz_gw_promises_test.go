package lookup_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/fakels"
)

// Attack: by-name lookup in an unsaved file gets the index's candidate list
// (and never asks gopls); a brand-new symbol only in an unsaved file gets an
// empty candidate list from the index without asking gopls.
func TestZZGWByNameUnsavedGetsCandidateList(t *testing.T) {
	f := newFx(t, nil)
	f.ls.Any = &fakels.Reply{Err: errors.New("gopls must not be asked")}

	// 1. Existing symbol whose single definition is in an unsaved file (a.go).
	for _, kind := range []Kind{KindDef, KindRefs} {
		res := f.lookup(Request{Kind: kind, Name: "ItemID", Dirty: map[string]int64{"a.go": 2}})
		if len(f.ls.Calls()) != 0 {
			t.Fatalf("%v: gopls was asked: %+v", kind, f.ls.Calls())
		}
		if res.Layer != index.LayerIndex || len(res.Hits) != 1 || res.Hits[0].Path != "a.go" {
			t.Fatalf("%v: want 1 candidate in a.go from index, got %+v", kind, res)
		}
		if res.Fallback != "a.go"+NoteUnsavedDef {
			t.Fatalf("%v: fallback %q", kind, res.Fallback)
		}
		if kind == KindRefs && !hasNote(res, NoteCandidates) {
			t.Fatalf("Refs missing NoteCandidates: %q", res.Notes)
		}
	}

	// 2. Symbol that does not exist on disk (e.g. newly written in unsaved buffer).
	for _, kind := range []Kind{KindDef, KindRefs} {
		res := f.lookup(Request{Kind: kind, Name: "UnsavedOnlySym", Dirty: map[string]int64{"a.go": 2}})
		if len(f.ls.Calls()) != 0 {
			t.Fatalf("%v: gopls was asked for unknown symbol: %+v", kind, f.ls.Calls())
		}
		if res.Layer != index.LayerIndex || len(res.Hits) != 0 || !res.Stale {
			t.Fatalf("%v: want empty stale index candidate list, got %+v", kind, res)
		}
	}
}

// Attack: Refs never shows text matches (neither on gopls failure, timeout,
// off, nor on by-name fallback).
func TestZZGWRefsNeverShowsTextMatches(t *testing.T) {
	f := newFx(t, map[string]string{
		"b.go": "package m\n\nfunc Two() {}\n",
		"c.go": "package m\n\nfunc Two() {}\nfunc use() { Two() }\n",
		"d.go": "package m\n\nvar _ = ItemID(0) // ItemID text mention\nvar s2 = \"ItemID\"\n",
	})

	// 1. Position Refs when gopls fails, is off, or times out: 0 hits, never text matches.
	for _, tc := range []struct {
		name string
		ls   *fakels.LS
		b    time.Duration
	}{
		{"nil gopls", nil, 0},
		{"ErrOff", &fakels.LS{Any: &fakels.Reply{Err: ErrOff}}, 0},
		// ErrElsewhere: the definitions, never text matches (zz_elsewhere_walk_test.go)
		{"crashed", &fakels.LS{Any: &fakels.Reply{Err: &RetryError{Reason: "crashed"}}}, 0},
		{"timed out", &fakels.LS{Any: &fakels.Reply{Block: true}}, 15 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := openFx(t, f.root, tc.ls)
			res, err := fx.svc.Lookup(context.Background(), Request{
				Kind:   KindRefs,
				Pos:    &Pos{Path: "a.go", Line: 3, Col: 6},
				Budget: tc.b,
			})
			if err != nil {
				t.Fatal(err)
			}
			if res.Layer != "" || len(res.Hits) != 0 || res.Counts != [index.NumGroups]int{} {
				t.Fatalf("%s: Refs leaked hits: layer=%q hits=%d counts=%v", tc.name, res.Layer, len(res.Hits), res.Counts)
			}
		})
	}

	// 2. By-name Refs with >1 definitions: returns only the 2 definitions, never the call site or text matches.
	res := f.lookup(Request{Kind: KindRefs, Name: "Two"})
	if res.Layer != index.LayerIndex || len(res.Hits) != 2 {
		t.Fatalf("by-name Two: layer=%q hits=%d (%+v)", res.Layer, len(res.Hits), res.Hits)
	}
	for _, h := range res.Hits {
		if h.Group != index.GroupCode || !strings.Contains(h.Text, "func Two") {
			t.Fatalf("by-name Refs returned non-definition hit: %+v", h)
		}
	}

	// 3. By-name Refs with 1 definition in unsaved file: returns only the definition, never d.go's references or strings/comments.
	res = f.lookup(Request{Kind: KindRefs, Name: "ItemID", Dirty: map[string]int64{"a.go": 1}})
	if res.Layer != index.LayerIndex || len(res.Hits) != 1 || res.Hits[0].Path != "a.go" {
		t.Fatalf("by-name unsaved ItemID: got %+v", res.Hits)
	}
}
