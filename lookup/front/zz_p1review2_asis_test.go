package front

import (
	"context"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/workspace"
)

// TestZZP1Review2DefinitionAsIsDoesNotStartGopls reproduces the unintended
// gopls startup in Handle.DefinitionAsIs (lookup/front/query.go:69-78 ->
// lookup/front/front.go:475-518): queryNow calls fr.acquire(ctx, f, a)
// before checking a.asIs. When gopls is not running (e.g. never started,
// stopped by StopNow, idle, cap, or memory), DefinitionAsIs spawns a new
// gopls process, emits StatusStarting, claims the per-repo lock, and only
// then fails in fr.asIs with errNotAsSent because f.loaded != cl.
func TestZZP1Review2DefinitionAsIsDoesNotStartGopls(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	fr := New(fk.options())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
	h := fr.Handle(root, ModeGopls, nil)
	if h.Gopls() != nil {
		t.Fatal("premise: gopls must not be running before DefinitionAsIs")
	}

	_, err = h.DefinitionAsIs(context.Background(), atCall(root), snap)
	if err == nil {
		t.Fatal("DefinitionAsIs succeeded when gopls was not running")
	}
	if cl := h.Gopls(); cl != nil {
		t.Fatalf("DefinitionAsIs started a gopls process (%v) when none was running (starts=%d)", cl, len(fk.methods("start")))
	}
	if n := len(fk.methods("start")); n != 0 {
		t.Fatalf("DefinitionAsIs spawned %d gopls processes; want 0", n)
	}
}
