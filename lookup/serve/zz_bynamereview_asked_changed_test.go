package serve

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

type loadingWindowLS struct {
	top     string
	entered chan struct{}
	release chan struct{}
}

func (g *loadingWindowLS) Definition(ctx context.Context, _ lookup.Loc, _ *workspace.Snapshot) (lookup.Answer, error) {
	select {
	case g.entered <- struct{}{}:
	default:
	}
	select {
	case <-g.release:
	case <-ctx.Done():
		return lookup.Answer{}, ctx.Err()
	}
	return lookup.Answer{Locs: []lookup.Loc{{Path: filepath.Join(g.top, "b.go"), Line: 3, Col: 6}}}, nil
}

func (*loadingWindowLS) DefinitionAsIs(context.Context, lookup.Loc, *workspace.Snapshot) (lookup.Answer, error) {
	return lookup.Answer{}, &lookup.NotAsIs{Why: "gopls loading"}
}

func (*loadingWindowLS) References(context.Context, lookup.Loc, *workspace.Snapshot) (lookup.Answer, error) {
	return lookup.Answer{}, lookup.ErrOff
}

// BIG (end-to-end): A wrong by-name jump is silently confirmed with no Stale
// mark when the asked file (a.go) changes on disk while gopls is loading.
// Two checks fail together:
//  1. byName's confirm does not check that at.Path kept snap's bytes, so it
//     returns same=true when gopls answers b.go:3 in the new a.go.
//  2. lookupwire.AtFast returns leg 1's v (Layer: "index") when same=true,
//     which causes ui's defAsk (v.Layer == wire.LayerGopls) to skip askedIn.
func TestZZByNameReviewWrongJumpSilentlyConfirmedWhenAskedFileChanges(t *testing.T) {
	const shadowedA = "package p\n\nfunc use() {\n\tHelper := 1\n\t_ = Helper\n}\n"
	const unshadowedA = "package p\n\nfunc use() {\n\t_ = 1\n\t_ = Helper\n}\n"

	r := revmapWindow(t, "a.go", map[string]string{"a.go": shadowedA, "b.go": afDef})
	ws, err := workspace.Open(context.Background(), r.top)
	if err != nil {
		t.Fatal(err)
	}
	ls := &loadingWindowLS{top: r.top, entered: make(chan struct{}, 1), release: make(chan struct{})}
	f := &feed{bufs: ui.NewControl(r.l.W, wire.NewHub(nil)).Unsaved, ov: &fakeOv{}, root: r.top}
	lk := lookupwire.New(lookup.New(ws, ls), f.sync).(lookupwire.Fast)
	r.l.W.SetDefFast(defFastFunc(lk, context.Background()))

	// Cmd-B on the shadowed local "_ = Helper" in a.go while gopls is loading:
	// byName jumps to b.go:3 (wrong — it's the local Helper := 1).
	r.open("a.go")
	r.ask("_ = Helper")
	r.until("by-name jump to b.go", func() bool {
		r.frame()
		return r.l.W.Summary().File == "b.go"
	})
	select {
	case <-ls.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("confirm did not reach gopls")
	}

	// While gopls loads, a.go changes on disk so line 5 now refers to b.go:3.
	r.disk("a.go", unshadowedA)
	close(ls.release)
	r.until("confirm settled", func() bool {
		r.frame()
		return !r.l.W.Busy()
	})
	r.frame()
	if msg := r.l.W.Message(); !strings.Contains(msg, "Stale") {
		t.Fatalf("wrong by-name jump silently confirmed after a.go changed on disk: strip=%q", msg)
	}
}
