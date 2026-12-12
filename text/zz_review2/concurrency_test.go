package zz_review2

import (
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/history"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Many goroutines apply (fresh and stale), a subscriber re-enters Apply,
// subscribers come and go, readers rebuild old revisions, and a history
// undoes and redoes. Checks: no deadlock, every subscriber sees consecutive
// revisions, the log replays to the head, SnapshotAt agrees with replay.
func TestConcurrencyHammer(t *testing.T) {
	const base = "The quick brown fox\njumps over the lazy dog\n"
	b := buffer.New(rope.FromString(base), buffer.Options{})
	h := history.New(b, history.Options{})
	var bad atomic.Value
	report := func(s string) { bad.CompareAndSwap(nil, s) }

	// A permanent subscriber checking order, re-entering now and then.
	var last atomic.Uint64
	var reentered atomic.Int64
	b.Subscribe(func(ev buffer.Event) {
		if ev.Before.Rev()+1 != ev.After.Rev() || ev.Entry.Rev != ev.After.Rev() {
			report("event with inconsistent revisions")
		}
		if got := applyStr(ev.Before.Text().String(), ev.Entry.Changes); got != ev.After.Text().String() {
			report("event Changes do not turn Before into After")
		}
		if !last.CompareAndSwap(uint64(ev.Entry.Rev)-1, uint64(ev.Entry.Rev)) {
			report("subscriber saw revisions out of order or with a gap")
		}
		if ev.Entry.Actor != 9 && ev.Entry.Rev%50 == 0 {
			s := b.Snapshot()
			n := s.Text().Len()
			b.Apply(buffer.Tx{Actor: 9, Base: s.Rev(), Changes: mustSet(t, n, change.Replace{Start: n, End: n, Text: "!"})})
			b.SnapshotAt(s.Rev() / 2)
			b.Snapshot().ChangesSince(0)
			reentered.Add(1)
		}
	})

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for g := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := rand.New(rand.NewPCG(uint64(g), 1))
			var stale *buffer.Snapshot
			for i := range 3000 {
				s := b.Snapshot()
				if stale == nil || i%97 == 0 {
					stale = s
				}
				from := s
				if r.IntN(3) == 0 {
					from = stale
				}
				txt := from.Text().String()
				st := r.IntN(len(txt) + 1)
				en := st + r.IntN(min(3, len(txt)-st)+1)
				cs := mustSet(t, len(txt), change.Replace{Start: st, End: en, Text: "xy\n"[:r.IntN(4)]})
				if _, err := b.Apply(buffer.Tx{Actor: buffer.ActorID(g + 1), Base: from.Rev(), Changes: cs}); err != nil {
					report("apply: " + err.Error())
				}
			}
		}()
	}
	// Undo / redo.
	wg.Add(1)
	go func() {
		defer wg.Done()
		r := rand.New(rand.NewPCG(5, 5))
		for range 1500 {
			a := buffer.ActorID(1 + r.IntN(4))
			if r.IntN(2) == 0 {
				h.Undo(a)
			} else {
				h.Redo(a)
			}
		}
	}()
	// Subscribe / cancel churn and readers.
	var aux sync.WaitGroup
	for range 2 {
		aux.Add(1)
		go func() {
			defer aux.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				var prev atomic.Uint64
				cancel := b.Subscribe(func(ev buffer.Event) {
					if p := prev.Swap(uint64(ev.Entry.Rev)); p != 0 && p+1 != uint64(ev.Entry.Rev) {
						report("short-lived subscriber saw a gap")
					}
				})
				s := b.Snapshot()
				if s.Rev() > 3 {
					rev := s.Rev() - buffer.Rev(rand.IntN(int(min(s.Rev(), 300))))
					old, err := b.SnapshotAt(rev)
					if err != nil {
						report("SnapshotAt: " + err.Error())
					} else {
						via, _ := s.At(rev)
						if old.Text().String() != via.Text().String() {
							report("SnapshotAt and Snapshot.At disagree")
						}
					}
					unpin, err := b.Pin(rev)
					if err == nil {
						unpin()
						unpin()
					}
				}
				cancel()
				cancel()
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(stop); aux.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(120 * time.Second):
		t.Fatal("deadlock: hammer did not finish in 120 s")
	}
	if s := bad.Load(); s != nil {
		t.Fatal(s)
	}
	s := b.Snapshot()
	text := base
	for e := range s.Entries(0) {
		text = applyStr(text, e.Changes)
	}
	if text != s.Text().String() {
		t.Fatal("log replay does not give the head")
	}
	// Inverses replay back to the opened text.
	back := text
	var invs []change.Set
	for e := range s.Entries(0) {
		invs = append(invs, e.Inverse)
	}
	for i := len(invs) - 1; i >= 0; i-- {
		back = applyStr(back, invs[i])
	}
	if back != base {
		t.Fatal("inverses do not replay to the opened text")
	}
	if cs, _ := s.ChangesSince(0); applyStr(base, cs) != text {
		t.Fatal("ChangesSince(0) does not give the head")
	}
	h.Close()
	t.Logf("head %d, subscriber re-entered %d times, last delivered %d", s.Rev(), reentered.Load(), last.Load())
	if last.Load() != uint64(b.Snapshot().Rev()) {
		t.Errorf("subscriber saw up to %d, head is %d", last.Load(), b.Snapshot().Rev())
	}
}

// A subscriber that applies an edit for every human entry: its entry must
// arrive after the triggering event reached every subscriber, and nothing
// deadlocks when two goroutines apply at once.
func TestSubscriberReentryOrder(t *testing.T) {
	b := buffer.New(rope.FromString(""), buffer.Options{})
	var mu sync.Mutex
	var seenA, seenB []buffer.Rev
	b.Subscribe(func(ev buffer.Event) {
		mu.Lock()
		seenA = append(seenA, ev.Entry.Rev)
		mu.Unlock()
		if ev.Entry.Actor == 1 {
			s := b.Snapshot()
			b.Apply(buffer.Tx{Actor: 2, Base: s.Rev(), Changes: mustSet(t, s.Text().Len(), change.Replace{Text: "e"})})
		}
	})
	b.Subscribe(func(ev buffer.Event) {
		mu.Lock()
		seenB = append(seenB, ev.Entry.Rev)
		mu.Unlock()
	})
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 500 {
				s := b.Snapshot()
				b.Apply(buffer.Tx{Actor: 1, Base: s.Rev(), Changes: mustSet(t, s.Text().Len(), change.Replace{Text: "h"})})
			}
		}()
	}
	wg.Wait()
	head := b.Snapshot().Rev()
	if head != 4000 {
		t.Fatalf("head %d, want 4000", head)
	}
	for _, seen := range [][]buffer.Rev{seenA, seenB} {
		if len(seen) != 4000 {
			t.Fatalf("subscriber saw %d events of 4000", len(seen))
		}
		for i, r := range seen {
			if r != buffer.Rev(i+1) {
				t.Fatalf("event %d has revision %d", i, r)
			}
		}
	}
}
