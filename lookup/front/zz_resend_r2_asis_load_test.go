package front

// Round-2 review: asIs (query.go:328-331) calls f.applyMarks() BEFORE checking
// f.load.Load() != nil, reversing the release-acquire order that recheck
// (query.go:297-298) relies on:
//
//   recheck (no f.mu):  1. f.queue(ms)        2. f.load.CompareAndSwap(ld, nil)
//   asIs    (f.mu):     1. f.applyMarks()     2. f.load.Load() != nil
//
// If recheck queues the load sweep's marks and clears f.load after asIs drains
// f.marks (while applyMarks loops over prior marks, after unlocking f.pmu) and
// before asIs reads f.load, asIs observes f.load == nil and an unmarked f.sent,
// answering as "same" (err == nil) for a file whose load-sweep mark is already
// queued. Through Handle.DefinitionAsIs, if gopls answers ErrNoIdent on the
// stale bytes, DefinitionAsIs returns ErrNoIdent without running the second
// asIs check; if a walk-first Definition re-sends the file (W -> resend -> W)
// while DefinitionAsIs is in flight, the second asIs check also sees f.sent == W
// and DefinitionAsIs returns gopls's stale locations with err == nil.

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
)

func staleMarks(cl *goplsclient.Client, n int) []mark {
	ms := make([]mark, n)
	for i := range ms {
		ms[i] = mark{cl: cl, path: "gone.go"}
	}
	return ms
}

func TestZZResendR2AsIsMissesLoadSweepMark(t *testing.T) {
	t.Run("asIs_returns_same", func(t *testing.T) {
		r := newSentRig(t)
		write(t, r.x(), srcW)
		snap := r.snap()
		r.def(snap)
		r.until("textDocument/definition") // drain warm request before holding DefinitionAsIs

		var f *folder
		withLock(&r.h.fr.mu, func() { f = r.h.fr.folders[r.root] })
		cl := r.h.Gopls()

		// Place folder in the exact post-answered / mid-load-sweep state:
		// f.status == StatusReady, f.load != nil with since before x.go's mtime,
		// and prior-client marks in f.marks so applyMarks takes a measurable
		// window after unlocking f.pmu before returning to asIs.
		var tbl map[string]workspace.Blob
		withLock(&f.mu, func() { tbl = maps.Clone(f.sent) })
		ld := &loadRec{cl: cl, since: time.Now().Add(-time.Hour).UnixNano(), table: tbl}
		f.load.Store(ld)
		f.queue(staleMarks(cl, 200_000))

		asisDone := make(chan error, 1)
		go func() {
			_, err := r.h.fr.asIs(context.Background(), f, cl, snap)
			asisDone <- err
		}()

		// Deterministic hand-off: either asIs refuses before draining f.marks
		// (fixed: f.load checked before applyMarks), or applyMarks drains
		// f.marks and unlocks f.pmu while still looping before f.load.Load().
		var err error
		rechecked := false
		for {
			select {
			case err = <-asisDone:
				goto done
			default:
			}
			var empty bool
			withLock(&f.pmu, func() { empty = len(f.marks) == 0 })
			if empty {
				r.h.fr.recheck(f, cl, nil, true)
				rechecked = true
				err = <-asisDone
				goto done
			}
		}
	done:
		var na *lookup.NotAsIs
		if !errors.As(err, &na) || (na.Why != "gopls loading" && na.Why != "other") {
			t.Fatalf("fr.asIs after recheck queued load-sweep mark and cleared f.load (rechecked=%v): err = %v, want NotAsIs(gopls loading|other)", rechecked, err)
		}
	})

	t.Run("DefinitionAsIs_returns_ErrNoIdent_from_stale_gopls", func(t *testing.T) {
		r := newSentRig(t)
		write(t, r.x(), srcW)
		snap := r.snap()
		r.def(snap)
		r.until("textDocument/definition") // drain warm request before holding DefinitionAsIs

		var f *folder
		withLock(&r.h.fr.mu, func() { f = r.h.fr.folders[r.root] })
		cl := r.h.Gopls()

		var tbl map[string]workspace.Blob
		withLock(&f.mu, func() { tbl = maps.Clone(f.sent) })
		ld := &loadRec{cl: cl, since: time.Now().Add(-time.Hour).UnixNano(), table: tbl}
		f.load.Store(ld)
		f.queue(staleMarks(cl, 200_000))

		// Stale gopls has G where this position has no identifier.
		r.fk.set("def.json", "ERR:no identifier found")
		t.Cleanup(func() { r.fk.unset("def.json") })

		asisDone := make(chan error, 1)
		go func() {
			_, err := r.h.DefinitionAsIs(context.Background(), atCall(r.root), snap)
			asisDone <- err
		}()

		var err error
		for {
			select {
			case err = <-asisDone:
				goto done
			default:
			}
			var empty bool
			withLock(&f.pmu, func() { empty = len(f.marks) == 0 })
			if empty {
				r.h.fr.recheck(f, cl, nil, true)
				err = <-asisDone
				goto done
			}
		}
	done:
		var na *lookup.NotAsIs
		if !errors.As(err, &na) {
			t.Fatalf("Handle.DefinitionAsIs missed load-sweep mark and returned %v (want *lookup.NotAsIs)", err)
		}
	})

	t.Run("DefinitionAsIs_returns_stale_location_after_concurrent_resend", func(t *testing.T) {
		r := newSentRig(t)
		write(t, r.x(), srcW)
		snap := r.snap()
		r.def(snap)
		r.until("textDocument/definition") // drain warm request before holding DefinitionAsIs

		var f *folder
		withLock(&r.h.fr.mu, func() { f = r.h.fr.folders[r.root] })
		cl := r.h.Gopls()

		var tbl map[string]workspace.Blob
		withLock(&f.mu, func() { tbl = maps.Clone(f.sent) })
		ld := &loadRec{cl: cl, since: time.Now().Add(-time.Hour).UnixNano(), table: tbl}
		f.load.Store(ld)
		f.queue(staleMarks(cl, 200_000))

		// Fake gopls answers DefinitionAsIs with a stale location in x.go:3 while held.
		xURI, err := goplsclient.PathToURI(r.x())
		if err != nil {
			t.Fatal(err)
		}
		staleLoc, _ := json.Marshal([]map[string]any{{
			"uri": xURI,
			"range": map[string]any{
				"start": map[string]int{"line": 2, "character": 5},
				"end":   map[string]int{"line": 2, "character": 6},
			},
		}})
		r.fk.set("def.json", string(staleLoc))
		r.fk.set("hold", "")
		held := true
		unhold := func() {
			if held {
				held = false
				r.fk.unset("hold")
			}
		}
		t.Cleanup(unhold)

		type res struct {
			ans lookup.Answer
			err error
		}
		asisDone := make(chan res, 1)
		go func() {
			ans, err := r.h.DefinitionAsIs(context.Background(), atCall(r.root), snap)
			asisDone <- res{ans, err}
		}()

		got := func() res {
			for {
				select {
				case g := <-asisDone:
					return g
				default:
				}
				var empty bool
				withLock(&f.pmu, func() { empty = len(f.marks) == 0 })
				if empty {
					r.h.fr.recheck(f, cl, nil, true)
					break
				}
			}

			// Wait until either DefinitionAsIs refused (fixed) or it entered gopls.
			for {
				select {
				case g := <-asisDone:
					return g
				case m := <-r.reqs:
					if m == "textDocument/definition" {
						goto inGopls
					}
				}
			}
		inGopls:

			// While DefinitionAsIs is waiting on the stale reply, a walk-first
			// Definition runs send: it applies the load-sweep mark (W -> resend)
			// and re-sends x.go (writing into stdin pipe), restoring f.sent["x.go"] = W.
			defDone := make(chan error, 1)
			go func() {
				_, err := r.h.Definition(context.Background(), atCall(r.root), snap)
				defDone <- err
			}()
			deadline := time.Now().Add(5 * time.Second)
			for {
				var empty bool
				withLock(&f.pmu, func() { empty = len(f.marks) == 0 })
				var sentOK bool
				withLock(&f.mu, func() { sentOK = f.sent["x.go"] == snap.Files["x.go"] })
				if empty && sentOK {
					break
				}
				if time.Now().After(deadline) {
					unhold()
					t.Fatal("walk-first Definition did not apply marks and update f.sent in 5s")
				}
				time.Sleep(time.Millisecond)
			}

			// Release gopls: DefinitionAsIs gets the stale location, runs its
			// second fr.asIs (which sees f.sent["x.go"] == W == cur and f.marks == nil),
			// and returns the stale location with err == nil!
			unhold()
			g := <-asisDone
			<-defDone
			return g
		}()

		var na *lookup.NotAsIs
		if !errors.As(got.err, &na) {
			t.Fatalf("Handle.DefinitionAsIs returned stale locs=%+v err=%v (want *lookup.NotAsIs)", got.ans.Locs, got.err)
		}
	})
}
