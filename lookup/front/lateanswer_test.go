package front

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// R100: an answer of the lookups service is handed back only if the
// service was alive when it was handed back (handBack: an atomic load of
// dead, which die sets with a compare-and-swap, so every answer is either
// handed back before the death is recorded or dropped). This pins the
// "dropped" side without depending on the scheduler: the rename is asked
// only once the fake gopls holds the definition, so it cannot be answered
// before the death (the rev3 test sleeps instead, and under load its
// rename can reach gopls before the definition and be answered, correctly,
// before the death).
func TestRenameInFlightAtTheDeathIsDropped(t *testing.T) {
	for range 3 {
		fk := newFake(t)
		fr := newHooked(t, fk.options())
		root := newRepo(t)
		at := atCall(root)
		fr.answer(t, at)
		before := fakeCount(fk, "textDocument/definition")

		fk.set("hold", "") // gopls answers no definition now, and nothing queued behind it
		defDone := make(chan error, 1)
		go func() { _, err := fr.def(context.Background(), t, at); defDone <- err }()
		waitFake(t, fk, "textDocument/definition", before+1) // the definition is in gopls, held
		renDone := make(chan error, 1)
		snap := snapOf(t, at.Path)
		go func() { _, err := fr.Rename(context.Background(), at, snap, "Renamed"); renDone <- err }()
		// The fake reads nothing while it holds the definition: the rename,
		// written or not yet, cannot be answered before the hold ends, which
		// is after the death. The sleep makes "written and waiting" the
		// usual case; the outcome does not depend on it.
		time.Sleep(100 * time.Millisecond)

		if !fr.goBg(func() { panic("lookups die with a rename in flight") }) {
			t.Fatal("setup: the job did not start")
		}
		for end := time.Now().Add(5 * time.Second); fr.dead.Load() == nil; {
			if time.Now().After(end) {
				t.Fatal("not marked dead")
			}
			time.Sleep(time.Millisecond)
		}
		fk.unset("hold")
		for name, ch := range map[string]chan error{"definition": defDone, "rename": renDone} {
			select {
			case err := <-ch:
				if !errors.Is(err, ErrDead) {
					t.Fatalf("the %s in flight when the service died: %v, want ErrDead (its answer came after the death)", name, err)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("the %s in flight never returned", name)
			}
		}
	}
}

// fakeCount is how many requests of method the fake gopls has read.
func fakeCount(fk *fake, method string) int {
	b, _ := os.ReadFile(filepath.Join(fk.dir, "log"))
	return strings.Count(string(b), `"method":"`+method+`"`)
}

func waitFake(t *testing.T, fk *fake, method string, n int) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); fakeCount(fk, method) < n; {
		if time.Now().After(end) {
			t.Fatalf("the fake gopls never read %s #%d", method, n)
		}
		time.Sleep(2 * time.Millisecond)
	}
}
