package front

import (
	"context"
	"errors"
	"testing"
	"time"
)

// R100 (rev3): a rename whose answer from gopls lands after the lookups
// service was marked dead must be dropped (ErrDead), like a definition's:
// otherwise the editor applies rename edits from a dead service to the
// person's buffers. The fake answers in order, so a held definition keeps
// the rename (and the death's shutdown) queued behind it; the service dies
// while both are in flight; then the fake answers all of them. A refusal
// (any error) is a pass; a rename that comes back as a success is the
// finding. The race with the death's shutdown makes one trial
// nondeterministic, so up to eight are run.
func TestRev3R100LateRenameAfterDeathIsDropped(t *testing.T) {
	for i := range 8 {
		if !t.Run("trial", rev3LateRename) {
			t.Fatalf("trial %d: a late rename from a dead lookups service came back as a success", i)
		}
	}
}

func rev3LateRename(t *testing.T) {
	fk := newFake(t)
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	at := atCall(root)
	fr.answer(t, at) // gopls up, folder fed
	before := fakeCount(fk, "textDocument/definition")

	fk.set("hold", "")
	defDone := make(chan error, 1)
	go func() { _, err := fr.def(context.Background(), t, at); defDone <- err }()
	waitFake(t, fk, "textDocument/definition", before+1) // the fake holds the definition (manager ruling 2026-11-26)
	type res struct {
		n   int
		err error
	}
	renDone := make(chan res, 1)
	snap := snapOf(t, at.Path)
	go func() {
		r, err := fr.Rename(context.Background(), at, snap, "Renamed")
		renDone <- res{len(r.Edits), err}
	}()
	time.Sleep(150 * time.Millisecond) // the rename is written to gopls and waits behind the definition

	if !fr.goBg(func() { panic("rev3: lookups die with a rename in flight") }) {
		t.Fatal("setup: the job did not start")
	}
	for end := time.Now().Add(5 * time.Second); fr.dead.Load() == nil; {
		if time.Now().After(end) {
			t.Fatal("the service was not marked dead")
		}
		time.Sleep(5 * time.Millisecond)
	}
	fk.unset("hold")

	select {
	case err := <-defDone:
		if !errors.Is(err, ErrDead) {
			t.Logf("held definition after the death: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the held definition never returned")
	}
	select {
	case r := <-renDone:
		if r.err == nil {
			t.Fatalf("a rename answered after the lookups service died returned %d edits and no error, want ErrDead: late rename edits from a dead service reach the editor", r.n)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the rename in flight when the service died never returned")
	}
}
