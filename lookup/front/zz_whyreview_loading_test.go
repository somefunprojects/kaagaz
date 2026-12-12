package front

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// BIG: lookup/front/query.go:69-75 checks f.live() (front.go:551-559), which
// returns nil both when r.cl == nil (no gopls running) AND when r.cl != nil &&
// f.loaded != r.cl (gopls IS running for the repo, e.g. serving another worktree,
// and has not loaded this worktree yet). queryNow:73 labels both "gopls not running",
// shadowing asIs:173 ("gopls loading").
func TestZZWhyReviewUnloadedWorktreeOnRunningGoplsNotNotRunning(t *testing.T) {
	fk := newFake(t)
	main := newRepo(t)
	wt := linkedWorktree(t, main)

	wsMain, err := workspace.Open(context.Background(), main)
	if err != nil {
		t.Fatal(err)
	}
	snapMain, err := wsMain.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	wsWT, err := workspace.Open(context.Background(), wt)
	if err != nil {
		t.Fatal(err)
	}
	snapWT, err := wsWT.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	fr := New(fk.options())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})

	hMain := fr.Handle(main, ModeGopls, nil)
	if _, err := hMain.Definition(context.Background(), atCall(main), snapMain); err != nil {
		t.Fatalf("warm main worktree: %v", err)
	}
	if hMain.Gopls() == nil {
		t.Fatal("premise: gopls must be running for the repo")
	}

	// Second worktree of the same repo: gopls IS running, wt is simply not loaded yet.
	hWT := fr.Handle(wt, ModeGopls, nil)
	_, err = hWT.DefinitionAsIs(context.Background(), atCall(wt), snapWT)
	var na *lookup.NotAsIs
	if !errors.As(err, &na) {
		t.Fatalf("DefinitionAsIs on unloaded worktree: err = %v, want *lookup.NotAsIs", err)
	}
	if na.Why != "gopls loading" {
		t.Fatalf("DefinitionAsIs on unloaded worktree while repo gopls is running: Why = %q, want %q", na.Why, "gopls loading")
	}
}
