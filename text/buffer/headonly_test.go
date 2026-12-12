package buffer

import (
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Property (sequential): a HeadOnly transaction whose base is the head does
// exactly what the same transaction does without the flag; one whose base
// is older applies nothing, whatever it holds (also when a plain Apply
// would have rebased it without conflict): no revision, no event, the same
// snapshot, Result.Stale set and Rev the head.
func TestHeadOnlySequentialProperty(t *testing.T) {
	for seed := range uint64(300) {
		r := rand.New(rand.NewPCG(seed, 7))
		start := randText(r, 5+r.IntN(40))
		b := New(rope.FromString(start), Options{})
		twin := New(rope.FromString(start), Options{}) // the same edits without the flag
		texts := []string{start}
		events := 0
		cancel := b.Subscribe(func(Event) { events++ })
		for range 40 {
			head := Rev(len(texts) - 1)
			base := head
			if r.IntN(3) == 0 {
				base = Rev(r.IntN(len(texts)))
			}
			cs := randSet(r, texts[base])
			before, evBefore := b.Snapshot(), events
			res, err := b.Apply(Tx{Actor: ActorID(1 + r.IntN(2)), Base: base, Changes: cs, HeadOnly: true})
			if err != nil {
				t.Fatalf("seed %d: %v", seed, err)
			}
			if base != head {
				if !res.Stale || res.Rev != head || !res.Applied.IsEmpty() || len(res.Conflicts) > 0 || len(res.Coalesced) > 0 {
					t.Fatalf("seed %d: stale base %d at head %d: %+v", seed, base, head, res)
				}
				if b.Snapshot() != before || events != evBefore {
					t.Fatalf("seed %d: a stale head-only transaction changed the buffer or was published", seed)
				}
				continue
			}
			want, err := twin.Apply(Tx{Actor: 1, Base: base, Changes: cs})
			if err != nil {
				t.Fatalf("seed %d: twin: %v", seed, err)
			}
			if res.Stale || res.Rev != want.Rev || len(res.Conflicts) > 0 {
				t.Fatalf("seed %d: at the head: %+v, without the flag %+v", seed, res, want)
			}
			got := b.Snapshot().Text().String()
			if got != twin.Snapshot().Text().String() || got != applyNaive(texts[head], cs) {
				t.Fatalf("seed %d: text %q, without the flag %q", seed, got, twin.Snapshot().Text().String())
			}
			if res.Applied.IsEmpty() {
				if b.Snapshot().Rev() != head || events != evBefore {
					t.Fatalf("seed %d: an empty change made a revision", seed)
				}
				continue
			}
			if res.Rev != head+1 || events != evBefore+1 {
				t.Fatalf("seed %d: rev %d after head %d, %d event(s)", seed, res.Rev, head, events-evBefore)
			}
			texts = append(texts, got)
		}
		cancel()
	}
}

// Property (concurrent): while other goroutines type, every entry a
// HeadOnly transaction commits is its change, unrebased, on top of exactly
// the text it was computed from; subscribers see only those, and as many as
// were reported applied. Each merger wraps the whole text in a pair of
// marks, two insertions that a rebase over a keystroke would let through.
func TestHeadOnlyConcurrentProperty(t *testing.T) {
	const mergers, typists, rounds = 3, 3, 300
	const merger = ActorID(9)
	b := New(rope.FromString("seed\n"), Options{})
	var published, applied, stale atomic.Int64
	var bad atomic.Value
	cancel := b.Subscribe(func(ev Event) {
		if ev.Entry.Actor != merger {
			return
		}
		published.Add(1)
		before := ev.Before.Text().String()
		if got := ev.After.Text().String(); got != "<"+before+">" {
			bad.Store("a head-only entry is not its change on the text before it: " + got)
		}
		if ev.After.Rev() != ev.Before.Rev()+1 {
			bad.Store("revisions between a head-only entry and its base")
		}
	})
	defer cancel()
	var wg sync.WaitGroup
	for i := range typists {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := rand.New(rand.NewPCG(uint64(i), 1))
			for range rounds {
				cur := b.Snapshot()
				at := runeOff(r, cur.Text().String(), 0)
				cs, err := change.New(cur.Text().Len(), change.Replace{Start: at, End: at, Text: "k"})
				if err != nil {
					bad.Store(err.Error())
					return
				}
				if _, err := b.Apply(Tx{Actor: 1, Base: cur.Rev(), Changes: cs}); err != nil {
					bad.Store(err.Error())
				}
			}
		}()
	}
	bases := make([]map[Rev]bool, mergers) // the bases of each merger's applied transactions
	for i := range mergers {
		bases[i] = map[Rev]bool{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range rounds {
				cur := b.Snapshot()
				n := cur.Text().Len()
				cs, err := change.New(n, change.Replace{Start: 0, End: 0, Text: "<"}, change.Replace{Start: n, End: n, Text: ">"})
				if err != nil {
					bad.Store(err.Error())
					return
				}
				res, err := b.Apply(Tx{Actor: merger, Base: cur.Rev(), Changes: cs, HeadOnly: true})
				switch {
				case err != nil:
					bad.Store(err.Error())
				case res.Stale:
					stale.Add(1)
					if !res.Applied.IsEmpty() || res.Rev == cur.Rev() {
						bad.Store("a stale result with something applied, or at its own base")
					}
				default:
					applied.Add(1)
					bases[i][cur.Rev()] = true
					if res.Rev != cur.Rev()+1 {
						bad.Store("applied, but not as the revision after its base")
					}
				}
			}
		}()
	}
	wg.Wait()
	if msg := bad.Load(); msg != nil {
		t.Fatal(msg)
	}
	if published.Load() != applied.Load() {
		t.Fatalf("%d head-only entries published, %d reported applied", published.Load(), applied.Load())
	}
	// the log holds exactly the applied ones, each right after its base
	n := int64(0)
	for e := range b.Snapshot().Entries(0) {
		if e.Actor != merger {
			continue
		}
		n++
		ok := false
		for _, m := range bases {
			ok = ok || m[e.Rev-1]
		}
		if !ok {
			t.Fatalf("the head-only entry at revision %d was computed against no merger's base %d", e.Rev, e.Rev-1)
		}
	}
	if n != applied.Load() {
		t.Fatalf("%d head-only entries in the log, %d reported applied", n, applied.Load())
	}
	t.Logf("%d applied, %d stale", applied.Load(), stale.Load())
}
