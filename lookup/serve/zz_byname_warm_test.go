package serve

// A definition answered by name while gopls loads starts gopls in the
// background (defFastFunc's warm): the walk-first question, its answer
// dropped; one at a time; it ends with the editor's life; the next click
// after the load asks gopls. Fails on editor: there the click walks first.

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/ui"
)

// warmLS is gopls not started: the as-is check says "not running" until a
// Definition answered; a Definition waits for load (or its context).
type warmLS struct {
	top     string
	load    chan struct{}
	mu      sync.Mutex
	asked   int // Definitions begun
	ended   []error
	entered chan struct{}
	loaded  bool
}

func (g *warmLS) Definition(ctx context.Context, _ lookup.Loc, _ *workspace.Snapshot) (lookup.Answer, error) {
	g.mu.Lock()
	g.asked++
	g.mu.Unlock()
	g.entered <- struct{}{}
	select {
	case <-g.load:
	case <-ctx.Done():
		g.mu.Lock()
		g.ended = append(g.ended, ctx.Err())
		g.mu.Unlock()
		return lookup.Answer{}, ctx.Err()
	}
	g.mu.Lock()
	g.loaded = true
	g.mu.Unlock()
	return lookup.Answer{Locs: []lookup.Loc{{Path: filepath.Join(g.top, "b.go"), Line: 3, Col: 6}}}, nil
}

func (g *warmLS) DefinitionAsIs(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot) (lookup.Answer, error) {
	g.mu.Lock()
	loaded := g.loaded
	g.mu.Unlock()
	if !loaded {
		return lookup.Answer{}, &lookup.NotAsIs{Why: "gopls not running"}
	}
	return g.Definition(ctx, at, snap)
}

func (*warmLS) References(context.Context, lookup.Loc, *workspace.Snapshot) (lookup.Answer, error) {
	return lookup.Answer{}, lookup.ErrOff
}

func (g *warmLS) count() (int, []error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.asked, append([]error(nil), g.ended...)
}

func warmRig(t *testing.T) (*warmLS, func(context.Context) ui.DefFastFunc) {
	t.Helper()
	top := gwr3Repo(t, map[string]string{"go.mod": afMod, "a.go": afUse, "b.go": afDef})
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	g := &warmLS{top: top, load: make(chan struct{}), entered: make(chan struct{}, 8)}
	lk := lookupwire.New(lookup.New(ws, g), nil).(lookupwire.Fast)
	return g, func(life context.Context) ui.DefFastFunc { return defFastFunc(lk, life) }
}

// notRunning: the word of an answer by name before gopls starts: plain
// "by name", no gopls word.
const notRunning = lookup.NoteByName

var warmReq = ui.DefRequest{Path: "a.go", Line: 3, Col: 14, Name: "Helper", Kind: ui.LookDef}

func (g *warmLS) waitEntered(t *testing.T) {
	t.Helper()
	select {
	case <-g.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("no warm reached gopls")
	}
}

func TestZZByNameWarmStartsGoplsOnce(t *testing.T) {
	g, mk := warmRig(t)
	fn := mk(context.Background())
	for i := range 3 { // three clicks while gopls loads: by name each, one warm
		v, c, err := fn(context.Background(), warmReq)
		if err != nil || c != nil || v.Fallback != notRunning || hitsOf(v) != "b.go:3" {
			t.Fatalf("click %d: confirm %v, %v, %+v", i, c != nil, err, v)
		}
		if i == 0 {
			g.waitEntered(t)
		}
	}
	if n, _ := g.count(); n != 1 {
		t.Fatalf("%d warms reached gopls, want 1", n)
	}
	close(g.load) // loaded: the next click asks gopls, answered first
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		v, c, err := fn(context.Background(), warmReq)
		if err == nil && v.Fallback != notRunning {
			if c == nil || hitsOf(v) != "b.go:3" {
				t.Fatalf("after the load: confirm %v, %+v", c != nil, v)
			}
			return
		}
		if time.Now().After(end) {
			t.Fatalf("still by name after the load: %+v", v)
		}
	}
}

func TestZZByNameWarmEndsWithLife(t *testing.T) {
	g, mk := warmRig(t)
	life, stop := context.WithCancel(context.Background())
	fn := mk(life)
	if v, _, err := fn(context.Background(), warmReq); err != nil || v.Fallback != notRunning {
		t.Fatalf("%v, %+v", err, v)
	}
	g.waitEntered(t)
	stop() // the editor closes
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, ended := g.count(); len(ended) == 1 {
			if !errors.Is(ended[0], context.Canceled) {
				t.Fatalf("the warm ended with %v", ended[0])
			}
			return
		}
		if time.Now().After(end) {
			t.Fatal("the warm outlived the editor")
		}
	}
}
