package front

// The as-is check's word while gopls does not hold the worktree, which
// decides whether go to definition answers by name (index/lookup
// LookupFast): another front holds the repo's lock: ErrElsewhere (the
// second process's click walks first, as before); none: "gopls not
// running"; the worktree added and no question answered there yet: "gopls
// loading", never a question that waits for the load.

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

func notAsIs(err error, why string) bool {
	var na *lookup.NotAsIs
	return errors.As(err, &na) && na.Why == why
}

// Fails on editor: the second front said "gopls not running".
func TestZZByNameAsIsElsewhere(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	o := fk.options()
	o.LockDir = realTemp(t)
	one, two := newHooked(t, o), newHooked(t, o)
	h := two.Handle(root, ModeGopls, nil)
	snap := snapOf(t, filepath.Join(root, "a.go"))
	if _, err := h.DefinitionAsIs(context.Background(), atCall(root), snap); !notAsIs(err, "gopls not running") {
		t.Fatalf("no gopls anywhere: %v", err)
	}
	one.answer(t, atCall(root)) // one holds the lock
	if _, err := h.DefinitionAsIs(context.Background(), atCall(root), snap); !errors.Is(err, lookup.ErrElsewhere) {
		t.Fatalf("held by another front: %v, want ErrElsewhere", err)
	}
	if n := len(fk.methods("start")); n != 1 {
		t.Fatalf("%d gopls started, want 1 (the check starts none)", n)
	}
	if err := one.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.DefinitionAsIs(context.Background(), atCall(root), snap); !notAsIs(err, "gopls not running") {
		t.Fatalf("the holder gone: %v", err)
	}
}

// Fails on editor: the check asked gopls, which waits for the load.
func TestZZByNameAsIsLoading(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	fr := newHooked(t, fk.options())
	h := fr.Handle(root, ModeGopls, nil)
	snap := snapOf(t, filepath.Join(root, "a.go"))
	fk.set("hold", "") // gopls loads: no answer yet
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := make(chan error, 1)
	go func() { _, err := h.Definition(ctx, atCall(root), snap); first <- err }() // the walk-first question
	waitStatus(t, h, StatusLoading)
	actx, acancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer acancel()
	if _, err := h.DefinitionAsIs(actx, atCall(root), snap); !notAsIs(err, "gopls loading") {
		t.Fatalf("loading: %v, want gopls loading", err)
	}
	fk.unset("hold")
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	waitStatus(t, h, StatusReady)
	if _, err := h.DefinitionAsIs(context.Background(), atCall(root), snap); err != nil {
		t.Fatalf("ready: %v", err)
	}
}
