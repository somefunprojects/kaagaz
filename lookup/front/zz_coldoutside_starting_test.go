package front

// The as-is check while a start is under way (the warm's question started
// gopls, its initialize not yet answered): a gopls runs and is loading, so
// "gopls loading", never "gopls not running" (the first-ten-minutes pass
// read "not running" while gopls was loading).

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// Fails on editor: "gopls not running" while the start ran.
func TestZZColdOutsideStartingIsLoading(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	fr := newHooked(t, fk.options())
	h := fr.Handle(root, ModeGopls, nil)
	snap := snapOf(t, filepath.Join(root, "a.go"))
	if _, err := h.DefinitionAsIs(context.Background(), atCall(root), snap); !notAsIs(err, "gopls not running") {
		t.Fatalf("none started: %v, want gopls not running", err)
	}
	fk.set("holdinit", "") // the start waits on initialize
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := make(chan error, 1)
	go func() { _, err := h.Definition(ctx, atCall(root), snap); first <- err }() // the warm's walk-first question
	waitFake(t, fk, "initialize", 1)
	actx, acancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer acancel()
	if _, err := h.DefinitionAsIs(actx, atCall(root), snap); !notAsIs(err, "gopls loading") {
		t.Fatalf("starting: %v, want gopls loading", err)
	}
	fk.unset("holdinit")
	if err := <-first; err != nil {
		t.Fatal(err)
	}
}
