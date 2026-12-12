package buffer

import (
	"bytes"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// TestApplyRacesFixAtRebaseAndReload checks that Fix() firing during
// rebase (compose) or followed by ReloadReadOnly cannot be overwritten by
// an in-flight Apply, including multi-edit batches and HeadOnly transactions.
func TestApplyRacesFixAtRebaseAndReload(t *testing.T) {
	t.Run("fix during rebaseOnto", func(t *testing.T) {
		b := New(rope.FromString("alpha beta gamma\n"), Options{})
		if _, err := b.Apply(Tx{Actor: 1, Base: 0, Changes: mustSet(t, 17, rp(17, 17, "delta\n"))}); err != nil {
			t.Fatal(err)
		}
		if _, err := b.Apply(Tx{Actor: 1, Base: 1, Changes: mustSet(t, 23, rp(23, 23, "epsilon\n"))}); err != nil {
			t.Fatal(err)
		}
		wantText := b.Snapshot().Text().String()

		// Base 0 is pinned, so SnapshotAt(0) does not fire logReadHook;
		// rebaseOnto's composeEntries fires logReadHook off b.mu.
		var fixed atomic.Bool
		hook := func(int) {
			if !b.mu.TryLock() {
				return
			}
			b.mu.Unlock()
			if fixed.CompareAndSwap(false, true) {
				b.Fix()
			}
		}
		logReadHook.Store(&hook)
		t.Cleanup(func() { logReadHook.Store(nil) })

		// Multi-edit batch against base 0, disjoint from revs 1 and 2.
		batch := mustSet(t, 17, rp(0, 5, "ALPHA"), rp(6, 10, "BETA"))
		res, err := b.Apply(Tx{Actor: 2, Base: 0, Changes: batch})
		if !fixed.Load() {
			t.Fatal("premise: logReadHook never fired during rebaseOnto")
		}
		snap := b.Snapshot()
		if !errors.Is(err, ErrReadOnly) || !snap.Fixed() || snap.Rev() != 2 || snap.Text().String() != wantText {
			t.Fatalf("err=%v res=%+v snap=(rev=%d fixed=%v text=%q)", err, res, snap.Rev(), snap.Fixed(), snap.Text().String())
		}
	})

	t.Run("fix then ReloadReadOnly during SnapshotAt", func(t *testing.T) {
		b := New(rope.FromString("hello world\n"), Options{})
		if _, err := b.Apply(Tx{Actor: 1, Base: 0, Changes: mustSet(t, 12, rp(12, 12, "a"))}); err != nil {
			t.Fatal(err)
		}
		if _, err := b.Apply(Tx{Actor: 1, Base: 1, Changes: mustSet(t, 13, rp(13, 13, "b"))}); err != nil {
			t.Fatal(err)
		}
		reloaded, err := Open(bytes.NewReader([]byte("reloaded\n")), Options{})
		if err != nil {
			t.Fatal(err)
		}

		var fixed atomic.Bool
		hook := func(int) {
			if fixed.CompareAndSwap(false, true) {
				b.Fix()
				if _, err := b.ReloadReadOnly(reloaded.Snapshot()); err != nil {
					t.Errorf("ReloadReadOnly: %v", err)
				}
			}
		}
		logReadHook.Store(&hook)
		t.Cleanup(func() { logReadHook.Store(nil) })

		batch := mustSet(t, 13, rp(0, 5, "HELLO"), rp(6, 11, "WORLD"))
		res, err := b.Apply(Tx{Actor: 2, Base: 1, Changes: batch})
		if !fixed.Load() {
			t.Fatal("premise: logReadHook never fired")
		}
		snap := b.Snapshot()
		if !errors.Is(err, ErrReadOnly) || !snap.Fixed() || snap.Rev() != 3 || res.Rev != 3 || snap.Text().String() != "reloaded\n" {
			t.Fatalf("err=%v res=%+v snap=(rev=%d fixed=%v text=%q)", err, res, snap.Rev(), snap.Fixed(), snap.Text().String())
		}
	})

	t.Run("commit preserves readOnly and raw if set on cur", func(t *testing.T) {
		b := New(rope.FromString("abc"), Options{})
		b.Fix()
		b.mu.Lock()
		cur := b.cur.Load()
		next, _ := b.commit(cur, Tx{Actor: 1}, mustSet(t, 3, rp(0, 0, "X")))
		b.mu.Unlock()
		if !next.Fixed() || next.raw != "abc" {
			t.Fatalf("commit cleared readOnly/raw: fixed=%v raw=%q", next.Fixed(), next.raw)
		}
	})
	t.Run("Fix wins lock ahead of racing ReloadReadOnly on roBytes", func(t *testing.T) {
		for range 20 {
			b, err := Open(bytes.NewReader([]byte("bad \xff\n")), Options{})
			if err != nil {
				t.Fatal(err)
			}
			valid, err := Open(bytes.NewReader([]byte("good\n")), Options{})
			if err != nil {
				t.Fatal(err)
			}
			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-start
				b.Fix()
			}()
			go func() {
				defer wg.Done()
				<-start
				if _, err := b.ReloadReadOnly(valid.Snapshot()); err != nil {
					t.Errorf("ReloadReadOnly: %v", err)
				}
			}()
			close(start)
			wg.Wait()

			snap := b.Snapshot()
			if !snap.Fixed() || !snap.ReadOnly() {
				t.Fatalf("after concurrent Fix and ReloadReadOnly: fixed=%v readOnly=%v", snap.Fixed(), snap.ReadOnly())
			}
			if _, err := b.Apply(Tx{Actor: 1, Base: snap.Rev(), Changes: mustSet(t, snap.Text().Len(), rp(0, 0, "X"))}); !errors.Is(err, ErrReadOnly) {
				t.Fatalf("Apply after Fix+ReloadReadOnly returned %v, want ErrReadOnly", err)
			}
		}
	})
}

// TestApplyRacesFixConcurrent hammers Apply (including multi-edit batches,
// unpinned stale rebases, and HeadOnly txs) concurrently with Fix() using a
// start barrier and mid-flight trigger, verifying that final.Rev() stays at
// the exact revision Fix() saw and no edit lands after Fix.
func TestApplyRacesFixConcurrent(t *testing.T) {
	for trial := range 20 {
		b := New(rope.FromString("line1\nline2\nline3\n"), Options{})
		// Advance to rev 2 so rev 1 is unpinned and stale Apply(Base: 1)
		// replays and rebases off b.mu.
		for range 2 {
			s := b.Snapshot()
			if _, err := b.Apply(Tx{Actor: 1, Base: s.Rev(), Changes: mustSet(t, s.Text().Len(), rp(s.Text().Len(), s.Text().Len(), "x"))}); err != nil {
				t.Fatal(err)
			}
		}
		unpinned, err := b.SnapshotAt(1)
		if err != nil {
			t.Fatal(err)
		}

		var mu sync.Mutex
		var lastEventRev Rev = 2
		var inflightReadyOnce sync.Once
		inflightReady := make(chan struct{})
		cancel := b.Subscribe(func(ev Event) {
			mu.Lock()
			lastEventRev = ev.After.Rev()
			mu.Unlock()
			if ev.After.Rev() >= 4 {
				inflightReadyOnce.Do(func() { close(inflightReady) })
			}
		})

		const workers = 4
		var readyWg sync.WaitGroup
		readyWg.Add(workers + 1)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for w := range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				readyWg.Done()
				<-start
				for step := range 25 {
					base := b.Snapshot()
					if step%2 == 0 {
						base = unpinned
					}
					n := base.Text().Len()
					cs, err := change.New(n,
						change.Replace{Start: 0, End: 0, Text: "a"},
						change.Replace{Start: n, End: n, Text: "z"},
					)
					if err != nil {
						t.Errorf("trial %d worker %d: change.New: %v", trial, w, err)
						return
					}
					_, err = b.Apply(Tx{
						Actor:    ActorID(w + 1),
						Base:     base.Rev(),
						Changes:  cs,
						HeadOnly: step%5 == 0,
					})
					if err != nil && !errors.Is(err, ErrReadOnly) {
						t.Errorf("trial %d worker %d: unexpected Apply err: %v", trial, w, err)
					}
				}
			}()
		}

		var fixSnap *Snapshot
		wg.Add(1)
		go func() {
			defer wg.Done()
			readyWg.Done()
			<-start
			<-inflightReady
			b.Fix()
			fixSnap = b.Snapshot()
		}()
		readyWg.Wait()
		close(start)
		wg.Wait()
		cancel()

		final := b.Snapshot()
		mu.Lock()
		evRev := lastEventRev
		mu.Unlock()
		if !fixSnap.Fixed() || !final.Fixed() || !final.ReadOnly() {
			t.Fatalf("trial %d: not fixed: fixSnap.Fixed=%v final.Fixed=%v final.ReadOnly=%v",
				trial, fixSnap.Fixed(), final.Fixed(), final.ReadOnly())
		}
		if final.Rev() != fixSnap.Rev() || evRev != fixSnap.Rev() || final.Text().String() != fixSnap.Text().String() {
			t.Fatalf("trial %d: edit landed after Fix: fixRev=%d finalRev=%d evRev=%d",
				trial, fixSnap.Rev(), final.Rev(), evRev)
		}
		var out bytes.Buffer
		if err := final.Encode(&out); err != nil {
			t.Fatalf("trial %d: Encode: %v", trial, err)
		}
		if out.String() != final.Text().String() {
			t.Fatalf("trial %d: Encode=%q != Text=%q", trial, out.String(), final.Text().String())
		}
		if _, err := b.Apply(Tx{Actor: 1, Base: final.Rev(), Changes: mustSet(t, final.Text().Len(), rp(0, 0, "!"))}); !errors.Is(err, ErrReadOnly) {
			t.Fatalf("trial %d: Apply after Fix returned %v, want ErrReadOnly", trial, err)
		}
	}
}
