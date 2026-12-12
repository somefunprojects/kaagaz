package front

import (
	"context"
	"errors"
	"testing"
	"time"
)

// R100 (review): Handle.Definition/References/Implementations wrap queryFor in
// defer safego.Catch so a panic inside lookup/front marks the lookups service
// dead (fr.die) and returns ErrDead. Handle.Rename has no safego.Catch, so a
// panic inside rename escapes straight to the caller (which in ui stops the
// whole editor instead of only stopping the lookups helper).
func TestZZNeonR100RenamePanicMarksLookupsDead(t *testing.T) {
	fk := newFake(t)
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	at := atCall(root)
	snap := snapOf(t, at.Path)

	h := fr.Handle(root, ModeGopls, nil)
	defer h.Release()

	// Route the folder first, then corrupt its internal repo pointer to
	// simulate a nil-dereference bug inside lookup/front during Rename.
	f, _, err := fr.route(context.Background(), at.Path, true)
	if err != nil {
		t.Fatal(err)
	}
	f.r = nil

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic inside Handle.Rename escaped to caller instead of marking lookups dead and returning ErrDead: %v", r)
		}
	}()
	_, err = h.Rename(ctx, at, snap, "Renamed")
	if !errors.Is(err, ErrDead) {
		t.Fatalf("Handle.Rename after internal panic = %v, want ErrDead", err)
	}
	if fr.dead.Load() == nil {
		t.Fatal("Front was not marked dead after Handle.Rename panicked")
	}
}
