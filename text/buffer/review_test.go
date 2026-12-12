package buffer

import (
	"errors"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Findings of the independent review, kept as regression tests.

func TestCoalescedReported(t *testing.T) {
	b := New(rope.FromString("teh cat\n"), Options{})
	if _, err := b.Apply(Tx{Actor: 1, Changes: mustSet(t, 8, rp(0, 3, "the"))}); err != nil {
		t.Fatal(err)
	}
	res, err := b.Apply(Tx{Actor: 2, Base: 0, Changes: mustSet(t, 8, rp(0, 3, "the"), rp(7, 7, "!"))})
	if err != nil {
		t.Fatal(err)
	}
	want := []Hunk{{0, rp(1, 3, "he")}} // trimmed: "eh" -> "he"
	if !slices.Equal(res.Coalesced, want) || len(res.Conflicts) != 0 || b.Snapshot().Text().String() != "the cat!\n" {
		t.Fatalf("coalesced %+v, conflicts %+v, text %q", res.Coalesced, res.Conflicts, b.Snapshot().Text().String())
	}
	// Nothing left to do: the result says why.
	res, _ = b.Apply(Tx{Actor: 3, Base: 0, Changes: mustSet(t, 8, rp(0, 3, "the"))})
	if res.Applied.IsEmpty() != true || len(res.Coalesced) != 1 {
		t.Fatalf("fully coalesced tx: %+v", res)
	}
}

func TestResolveMidRune(t *testing.T) {
	b := New(rope.FromString("éa"), Options{})
	b.Apply(Tx{Actor: 1, Changes: mustSet(t, 3, rp(0, 2, ""))})
	if off, err := b.Snapshot().Resolve(Stamped{Rev: 0, Off: 1}); !errors.Is(err, ErrOffset) {
		t.Errorf("Resolve of a mid-rune offset at its revision = %d, %v", off, err)
	}
	if off, err := b.Snapshot().Resolve(Stamped{Rev: 0, Off: 2}); err != nil || off != 0 {
		t.Errorf("Resolve(2) = %d, %v", off, err)
	}
}

// TestSubscriberMayCallAnything checks that a subscriber can call every
// method of the buffer, writes included, without deadlock, and that an
// entry it commits is delivered after the current one, in order.
func TestSubscriberMayCallAnything(t *testing.T) {
	calls := map[string]func(b *Buffer, cancel func(), unpin func()){
		"cancel":     func(b *Buffer, cancel, _ func()) { cancel() },
		"SnapshotAt": func(b *Buffer, _, _ func()) { b.SnapshotAt(0) },
		"unpin":      func(b *Buffer, _, unpin func()) { unpin() },
		"Pin":        func(b *Buffer, _, _ func()) { b.Pin(0) },
		"Subscribe":  func(b *Buffer, _, _ func()) { b.Subscribe(func(Event) {}) },
		"Save":       func(b *Buffer, _, _ func()) { b.Save(&discard{}) },
		"BeginTurn":  func(b *Buffer, _, _ func()) { b.BeginTurn(2) },
		"Apply": func(b *Buffer, _, _ func()) {
			s := b.Snapshot()
			if s.Rev() == 1 {
				b.Apply(Tx{Actor: 2, Base: s.Rev(), Changes: mustSetP(s.Text().Len(), rp(0, 0, "y"))})
			}
		},
	}
	for name, call := range calls {
		b := New(rope.FromString("abc"), Options{})
		unpin, _ := b.Pin(0)
		var cancel func()
		var seen []Rev
		cancel = b.Subscribe(func(ev Event) {
			seen = append(seen, ev.Entry.Rev)
			call(b, cancel, unpin)
		})
		done := make(chan struct{})
		go func() {
			b.Apply(Tx{Actor: 1, Changes: mustSetP(3, rp(0, 0, "x"))})
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("subscriber calling %s deadlocks Apply", name)
		}
		if name == "Apply" && !slices.Equal(seen, []Rev{1, 2}) {
			t.Errorf("re-entrant Apply: events %v, want [1 2]", seen)
		}
	}
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

func mustSetP(n int, edits ...change.Replace) change.Set {
	cs, err := change.New(n, edits...)
	if err != nil {
		panic(err)
	}
	return cs
}

// TestPanickingSubscriber checks that a panicking subscriber is cancelled,
// does not starve the others, and that the panic is raised again.
func TestPanickingSubscriber(t *testing.T) {
	b := New(rope.FromString(""), Options{})
	var got []Rev
	b.Subscribe(func(Event) { panic("boom") })
	b.Subscribe(func(ev Event) { got = append(got, ev.Entry.Rev) })
	func() {
		defer func() {
			p, ok := recover().(SubscriberPanic)
			if !ok || p.Rev != 1 || p.Value != "boom" || p.Error() == "" {
				t.Errorf("recovered %v", p)
			}
		}()
		b.Apply(Tx{Changes: mustSetP(0, rp(0, 0, "a"))})
	}()
	b.Apply(Tx{Base: 1, Changes: mustSetP(1, rp(0, 0, "b"))})
	if !slices.Equal(got, []Rev{1, 2}) {
		t.Errorf("other subscriber saw %v", got)
	}
}

// TestKeystrokeNeverWaitsOnStaleRebase checks, by counting log reads and
// not by timing, that the work a stale transaction does in proportion to
// how far behind it is runs without the buffer's lock, so a keystroke
// never waits behind it (design §6; before the rebase moved off the lock,
// one keystroke waited 51 ms behind it).
//
// Every read of the log (a composition for a rebase, a replay for
// SnapshotAt) reports its size through logReadHook on the goroutine doing
// it; the test is single-threaded, so TryLock failing there means that very
// goroutine holds the lock. Where the lock is free a keystroke is committed
// from the hook, as if typed at that moment: the stale transaction then has
// to retry over it, the contention the old timing test made with
// goroutines, but at every read instead of by chance.
//
// What it proves:
//   - a keystroke at the head reads no log at all;
//   - a stale transaction reads the log since its base with the lock free;
//     under the lock it reads only the tail committed since its previous
//     read (here one entry, at most maxTailUnderLock);
//   - SnapshotAt rebuilds an old revision with the lock free;
//   - the one exception is the starvation fallback (DECISIONS item 9): a
//     transaction overtaken four times by commits that touch it rebases
//     once from its base under the lock. Asserted to happen only then.
func TestKeystrokeNeverWaitsOnStaleRebase(t *testing.T) {
	const entries = 20_000
	buf := benchBuffer(entries)
	type read struct {
		n         int
		locked    bool
		overtaken int // keystrokes committed during this Apply before the read
	}
	var (
		reads  []read
		keys   int
		typeAt = -1 // where the hook types; -1: it does not
		inKey  bool
	)
	key := func(at int) {
		s := buf.Snapshot()
		if _, err := buf.Apply(Tx{Actor: 1, Base: s.Rev(), Changes: mustSetP(s.Text().Len(), rp(at, at, "k"))}); err != nil {
			t.Errorf("keystroke: %v", err)
		}
		keys++
	}
	hook := func(n int) {
		if inKey {
			t.Errorf("a keystroke at the head read %d log entries", n)
			return
		}
		locked := !buf.mu.TryLock()
		if !locked {
			buf.mu.Unlock()
		}
		reads = append(reads, read{n, locked, keys})
		if !locked && typeAt >= 0 {
			inKey = true
			key(typeAt)
			inKey = false
		}
	}
	logReadHook.Store(&hook)
	defer logReadHook.Store(nil)

	base, err := buf.SnapshotAt(0) // the saved revision: pinned, no replay
	if err != nil {
		t.Fatal(err)
	}
	stale := mustSetP(base.Text().Len(), rp(10, 20, "agent"))
	run := func(t *testing.T, at int) []read {
		reads, keys, typeAt = nil, 0, at
		head := buf.Snapshot().Rev()
		res, err := buf.Apply(Tx{Actor: 2, Base: 0, Changes: stale})
		typeAt = -1
		if err != nil || res.Rev <= head {
			t.Fatalf("stale apply: %+v, %v", res, err)
		}
		full := false
		for _, r := range reads {
			full = full || !r.locked && r.n >= entries
		}
		if !full {
			t.Fatalf("the stale transaction never read the log since its base off the lock: %+v", reads)
		}
		return reads
	}

	t.Run("typing elsewhere", func(t *testing.T) {
		for _, r := range run(t, 500_000) {
			if r.locked && r.n > 1 {
				t.Errorf("read %d log entries under the lock (one keystroke landed per read): %+v", r.n, reads)
			}
		}
	})
	t.Run("typing inside the stale edit", func(t *testing.T) {
		fallback := 0
		for _, r := range run(t, 15) {
			switch {
			case !r.locked || r.n <= 1:
			case r.overtaken >= 4:
				fallback++
			default:
				t.Errorf("read %d log entries under the lock after %d overtakes: %+v", r.n, r.overtaken, reads)
			}
		}
		if fallback > 1 {
			t.Errorf("rebased under the lock %d times in one Apply: %+v", fallback, reads)
		}
	})
	t.Run("old revision", func(t *testing.T) {
		reads = nil
		if _, err := buf.SnapshotAt(1000); err != nil {
			t.Fatal(err)
		}
		if len(reads) != 1 || reads[0].locked || reads[0].n != 1000 {
			t.Fatalf("SnapshotAt(1000) read %+v", reads)
		}
	})
}

// TestApplyDeliversOnlyItsOwnEvent checks the dispatcher's promise in work,
// not time: with several goroutines applying at once and a slow
// subscriber, every event is delivered on the goroutine whose Apply
// committed it, so no Apply ever runs subscribers for another's entry.
func TestApplyDeliversOnlyItsOwnEvent(t *testing.T) {
	b := New(rope.FromString(""), Options{})
	var mu sync.Mutex
	applier := map[ActorID]int64{}
	foreign := 0
	b.Subscribe(func(ev Event) {
		time.Sleep(20 * time.Microsecond)
		mu.Lock()
		if applier[ev.Entry.Actor] != goid() {
			foreign++
		}
		mu.Unlock()
	})
	var wg sync.WaitGroup
	for a := range ActorID(6) {
		wg.Go(func() {
			mu.Lock()
			applier[a] = goid()
			mu.Unlock()
			for range 300 {
				s := b.Snapshot()
				b.Apply(Tx{Actor: a, Base: s.Rev(), Changes: mustSetP(s.Text().Len(), rp(0, 0, "x"))})
			}
		})
	}
	wg.Wait()
	if foreign != 0 {
		t.Fatalf("%d events were delivered by another actor's Apply", foreign)
	}
}

// TestSubscriberGoexitResumes checks that delivery carries on after a
// subscriber exits its goroutine, with the rest of that event's
// subscribers and with entries a subscriber had committed meanwhile.
func TestSubscriberGoexitResumes(t *testing.T) {
	b := New(rope.FromString(""), Options{})
	var mu sync.Mutex
	var second []Rev
	b.Subscribe(func(ev Event) {
		if ev.Entry.Rev == 1 {
			s := b.Snapshot()
			b.Apply(Tx{Actor: 9, Base: s.Rev(), Changes: mustSetP(s.Text().Len(), rp(0, 0, "r"))})
			runtime.Goexit()
		}
	})
	b.Subscribe(func(ev Event) {
		mu.Lock()
		second = append(second, ev.Entry.Rev)
		mu.Unlock()
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.Apply(Tx{Actor: 1, Changes: mustSetP(0, rp(0, 0, "a"))})
	}()
	<-done
	s := b.Snapshot()
	b.Apply(Tx{Actor: 1, Base: s.Rev(), Changes: mustSetP(s.Text().Len(), rp(0, 0, "b"))})
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(second, []Rev{1, 2, 3}) {
		t.Fatalf("second subscriber saw %v, want [1 2 3]", second)
	}
}
