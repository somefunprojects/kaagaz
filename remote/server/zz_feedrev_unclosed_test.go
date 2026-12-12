package server

// Reviewer tests (feed review 1): zz_searchp1r2_test.go's promise (a request
// without overlays must not leave a close gopls refused unsaid) asked
// through the registered handlers and the dt (kgz) bridge, not through the
// test-only begin/update adapter that test now runs on.

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// zzRefuseCloseOpener stands in for a gopls that takes every text and
// refuses every close.
type zzRefuseCloseOpener struct {
	mu            sync.Mutex
	opens, closes int
}

func (o *zzRefuseCloseOpener) Open(string, int64, string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.opens++
	return nil
}

func (o *zzRefuseCloseOpener) Close(string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.closes++
	return errors.New("gopls refused the close")
}

func (o *zzRefuseCloseOpener) counts() (int, int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.opens, o.closes
}

func zzSaysUnclosed(r wire.LookupResult) bool {
	return slices.ContainsFunc(r.Notes, func(n string) bool { return strings.Contains(n, "still open in gopls") })
}

// TestZZHandlersNoOverlaysSayRefusedClose: the editor searches with fa.go
// unsaved (fed), saves it and searches again (the close is refused: said).
// Then a request with no overlays, from an older editor (HasOverlays false)
// and from kgz with no editor connected, must say it too and try the close
// again, as local does before every request.
func TestZZHandlersNoOverlaysSayRefusedClose(t *testing.T) {
	zzNoGopls(t)
	repo := zzFeedRepo(t, []string{"fa"})
	s := zzFeedServer(t, repo, &zzFeedOpener{})
	o := &zzRefuseCloseOpener{}
	s.lkMu.Lock()
	s.lkFeed.ov = o
	s.lkMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	search := func(ovs []remote.DirtyOverlay, has bool) wire.LookupResult {
		t.Helper()
		v, err := zzCall(ctx, s, remote.OpIndexSearch, remote.SearchReq{
			SearchRequest: wire.SearchRequest{Pattern: "Foofa"},
			Overlays:      ovs,
			HasOverlays:   has,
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

	search(zzOverlay("fa", 3, "package zzfeed\n\n// unsaved\nfunc Foofa() {}\n"), true)
	if opens, _ := o.counts(); opens == 0 {
		t.Fatal("the reference does not hold: the unsaved fa.go was not fed")
	}
	if r := search(nil, true); !zzSaysUnclosed(r) {
		t.Fatalf("the reference does not hold: a refused close is not said: %q", r.Notes)
	}

	_, before := o.counts()
	if r := search(nil, false); !zzSaysUnclosed(r) {
		t.Errorf("an older editor's request with no overlays: notes %q; want the refused close said", r.Notes)
	}
	if _, after := o.counts(); after == before {
		t.Errorf("an older editor's request with no overlays did not try the refused close again")
	}

	dtL := inproc.Listen("zz-feedrev-unclosed")
	t.Cleanup(func() { _ = dtL.Close() })
	go func() { _ = s.ServeDTListener(ctx, dtL) }()
	rw, err := dtL.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dt, err := wire.NewClient(ctx, rw, wire.Options{Peer: "dt-zz-unclosed", Workspace: wire.Workspace{ID: "ws-zz-feed"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dt.Close() })
	_, before = o.counts()
	r, err := dt.Search(ctx, wire.SearchRequest{Pattern: "Foofa"})
	if err != nil {
		t.Fatalf("kgz search: %v", err)
	}
	if !zzSaysUnclosed(r) {
		t.Errorf("kgz search with no editor connected: notes %q; want the refused close said", r.Notes)
	}
	if _, after := o.counts(); after == before {
		t.Errorf("kgz search with no editor connected did not try the refused close again")
	}
}
