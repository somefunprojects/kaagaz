package buffer

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// REGRESSION GUARDS. The reviewer of Tx.HeadOnly / Result.Stale expected
// each of these to fail and they pass; they are kept so that a later change
// to Apply, the dispatcher or the markers cannot quietly break them.

// zzMerge is a stand-in for a merge computed from the whole text: every
// line is rewritten (so a keystroke anywhere would be joined with it by a
// rebase) and a line naming the merge is added.
func zzMerge(text string, n int) string {
	return strings.ToUpper(text) + fmt.Sprintf("merge %d\n", n)
}

func zzWhole(t testing.TB, from, to string) change.Set {
	cs, err := change.New(len(from), change.Replace{Start: 0, End: len(from), Text: to})
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

func zzInsert(t testing.TB, n, at int, text string) change.Set {
	cs, err := change.New(n, change.Replace{Start: at, End: at, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

// Guard: a refused head-only transaction leaves nothing that any reader of
// the buffer can see, whatever else the transaction carries (a turn, a
// policy, a group hint, a note), and the buffer works as before afterwards.
func TestZZReviewHeadOnlyRefusedLeavesNoVisibleTrace(t *testing.T) {
	b := New(rope.FromString("one\ntwo\nthree\n"), Options{})
	events := 0
	defer b.Subscribe(func(Event) { events++ })()
	base := b.Snapshot()
	mk, err := b.AddMarker(marker.Spec{Start: 4, End: 7})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Apply(Tx{Actor: 1, Base: 0, Changes: zzInsert(t, 14, 5, "k")}); err != nil {
		t.Fatal(err)
	}
	unpin, err := b.Pin(1)
	if err != nil {
		t.Fatal(err)
	}
	defer unpin()
	turn := b.BeginTurn(2)
	head, evBefore, saved := b.Snapshot(), events, b.Saved()
	whole := zzWhole(t, base.Text().String(), zzMerge(base.Text().String(), 1))
	for i, tx := range []Tx{
		{Actor: 2, Changes: whole},
		{Actor: 2, Changes: whole, Turn: turn},
		{Actor: 2, Changes: whole, Group: GroupJoin, Note: "n"},
		{Actor: 1, Changes: zzInsert(t, 14, 14, "far from the keystroke\n"), Group: GroupNew},
	} {
		tx.HeadOnly = true
		res, err := b.Apply(tx)
		if err != nil {
			t.Fatalf("tx %d: %v", i, err)
		}
		if !res.Stale || res.Rev != head.Rev() || !res.Applied.IsEmpty() || res.Conflicts != nil || res.Coalesced != nil {
			t.Fatalf("tx %d: %+v", i, res)
		}
		if b.Snapshot() != head {
			t.Fatalf("tx %d: the buffer published a new snapshot for a refused transaction", i)
		}
	}
	if events != evBefore || b.Saved() != saved {
		t.Fatalf("events %d -> %d, saved %d -> %d", evBefore, events, saved, b.Saved())
	}
	if got, ok := b.Snapshot().Marker(mk.ID); !ok || got.Start != 4 || got.End != 8 {
		t.Fatalf("marker after the refusals: %+v %v", got, ok)
	}
	// the turn is still open and usable, and the head still takes a
	// head-only transaction
	cur := b.Snapshot().Text().String()
	res, err := b.Apply(Tx{Actor: 2, Base: head.Rev(), Changes: zzWhole(t, cur, zzMerge(cur, 2)), Turn: turn, HeadOnly: true})
	if err != nil || res.Stale || res.Rev != head.Rev()+1 || events != evBefore+1 {
		t.Fatalf("at the head after refusals: %+v, %v, %d event(s)", res, err, events-evBefore)
	}
	if got := b.Snapshot().Text().String(); got != zzMerge(cur, 2) {
		t.Fatalf("text %q", got)
	}
	if err := b.EndTurn(turn); err != nil {
		t.Fatal(err)
	}
}

// Guard: markers added and removed between the snapshot a head-only
// transaction was computed from and its Apply do not make it stale (the
// text is the same), are not lost by it, and move with it; subscribers get
// the snapshot with those markers as Before.
func TestZZReviewHeadOnlyMarkerPublishIsNotStale(t *testing.T) {
	text := "alpha\nbeta\ngamma\n"
	b := New(rope.FromString(text), Options{})
	gone, err := b.AddMarker(marker.Spec{Start: 0, End: 5})
	if err != nil {
		t.Fatal(err)
	}
	cur := b.Snapshot()
	added, err := b.AddMarker(marker.Spec{Start: 11, End: 16}) // "gamma"
	if err != nil {
		t.Fatal(err)
	}
	if !b.RemoveMarker(gone.ID) {
		t.Fatal("marker not removed")
	}
	if b.Snapshot() == cur || b.Snapshot().Rev() != cur.Rev() {
		t.Fatal("the test expects a marker publish at the same revision")
	}
	var before *Snapshot
	defer b.Subscribe(func(ev Event) { before = ev.Before })()
	// a line inserted before "gamma", as a whole-text replacement
	res, err := b.Apply(Tx{Actor: 2, Base: cur.Rev(), Changes: zzWhole(t, text, "alpha\nbeta\nnew\ngamma\n"), HeadOnly: true})
	if err != nil || res.Stale || res.Rev != cur.Rev()+1 {
		t.Fatalf("%+v, %v", res, err)
	}
	s := b.Snapshot()
	if got, ok := s.Marker(added.ID); !ok || got.Start != 15 || got.End != 20 {
		t.Fatalf("the marker added after the snapshot: %+v %v", got, ok)
	}
	if _, ok := s.Marker(gone.ID); ok {
		t.Fatal("the marker removed after the snapshot came back")
	}
	if before == nil || before == cur {
		t.Fatal("Before is the submitter's snapshot, not the head the change was applied to")
	}
	if _, ok := before.Marker(added.ID); !ok {
		t.Fatal("Before lacks the marker added before the commit")
	}
}

// Guard: the keystroke lands at the worst moments a subscriber can produce.
// One subscriber types on every event; a second, called after it for the
// same event, submits a merge computed from that event's After (now one
// keystroke behind: must be Stale) and then one computed from the head
// (must apply, as its exact text). No entry in the log joins a merge with
// a keystroke.
func TestZZReviewHeadOnlySubscriberKeystrokeBetween(t *testing.T) {
	b := New(rope.FromString("a\nb\n"), Options{})
	const human, agent = ActorID(1), ActorID(2)
	var staleSeen, applied, n int
	var failed string
	fail := func(f string, a ...any) {
		if failed == "" {
			failed = fmt.Sprintf(f, a...)
		}
	}
	typed := 0
	defer b.Subscribe(func(ev Event) {
		if typed >= 6 {
			return
		}
		typed++
		s := b.Snapshot()
		if _, err := b.Apply(Tx{Actor: human, Base: s.Rev(), Changes: zzInsert(t, s.Text().Len(), 1, "k")}); err != nil {
			fail("keystroke: %v", err)
		}
	})()
	defer b.Subscribe(func(ev Event) {
		if ev.Entry.Actor != human {
			return
		}
		head := b.Snapshot()
		if head.Rev() == ev.After.Rev() {
			return // the typist has stopped
		}
		n++
		old := ev.After.Text().String()
		res, err := b.Apply(Tx{Actor: agent, Base: ev.After.Rev(), Changes: zzWhole(t, old, zzMerge(old, n)), Note: n, HeadOnly: true})
		if err != nil || !res.Stale || res.Rev != head.Rev() || b.Snapshot() != head {
			fail("a merge computed before the keystroke: %+v, %v", res, err)
		}
		staleSeen++
		n++
		now := head.Text().String()
		res, err = b.Apply(Tx{Actor: agent, Base: head.Rev(), Changes: zzWhole(t, now, zzMerge(now, n)), Note: n, HeadOnly: true})
		if err != nil || res.Stale || res.Rev != head.Rev()+1 {
			fail("a merge computed at the head: %+v, %v", res, err)
		}
		applied++
	})()
	s := b.Snapshot()
	if _, err := b.Apply(Tx{Actor: human, Base: 0, Changes: zzInsert(t, s.Text().Len(), 0, "k")}); err != nil {
		t.Fatal(err)
	}
	if failed != "" {
		t.Fatal(failed)
	}
	if staleSeen == 0 || applied != staleSeen {
		t.Fatalf("%d stale, %d applied", staleSeen, applied)
	}
	zzCheckMergeEntries(t, b.Snapshot(), agent, applied)
}

// zzCheckMergeEntries checks that the log of s holds exactly want entries
// by actor, each turning the text before it into zzMerge of that text.
func zzCheckMergeEntries(t *testing.T, s *Snapshot, actor ActorID, want int) {
	t.Helper()
	text := mustAt(t, s, 0).Text().String()
	got := 0
	for e := range s.Entries(0) {
		next := applyNaive(text, e.Changes)
		if e.Actor == actor {
			got++
			if n, _ := e.Note.(int); next != zzMerge(text, n) {
				t.Fatalf("revision %d: the merge entry is not its merge of the text before it:\n before %q\n after  %q", e.Rev, text, next)
			}
		}
		text = next
	}
	if text != s.Text().String() {
		t.Fatalf("the log does not lead to the text")
	}
	if got != want {
		t.Fatalf("%d merge entries in the log, %d reported applied", got, want)
	}
}

func mustAt(t *testing.T, s *Snapshot, rev Rev) *Snapshot {
	t.Helper()
	at, err := s.At(rev)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// Guard: a malformed head-only transaction behind the head gets its error,
// not Stale (a caller that retries on Stale never loops on a transaction
// that could not apply at any head), and applies nothing. An empty change
// is not stale at the head and stale behind it.
func TestZZReviewHeadOnlyStaleAndErrors(t *testing.T) {
	b := New(rope.FromString("abc\n"), Options{})
	if _, err := b.Apply(Tx{Actor: 1, Base: 0, Changes: zzInsert(t, 4, 0, "k")}); err != nil {
		t.Fatal(err)
	}
	ok := zzInsert(t, 4, 4, "x\n")
	head := b.Snapshot()
	for name, c := range map[string]struct {
		tx   Tx
		want error
	}{
		"future base":  {Tx{Actor: 2, Base: 7, Changes: ok}, ErrRev},
		"closed turn":  {Tx{Actor: 2, Base: 0, Changes: ok, Turn: 99}, ErrTurn},
		"bad group":    {Tx{Actor: 2, Base: 0, Changes: ok, Group: 9}, ErrTx},
		"wrong length": {Tx{Actor: 2, Base: 0, Changes: zzInsert(t, 9, 0, "x")}, nil},
	} {
		c.tx.HeadOnly = true
		res, err := b.Apply(c.tx)
		if err == nil || c.want != nil && !errors.Is(err, c.want) {
			t.Fatalf("%s: %+v, %v", name, res, err)
		}
		if res.Stale || !res.Applied.IsEmpty() || b.Snapshot() != head {
			t.Fatalf("%s: %+v", name, res)
		}
	}
	// An empty change at the head is not stale and makes no revision; the
	// same change behind the head is stale (empty against the old text says
	// nothing about the new one).
	same := zzWhole(t, "kabc\n", "kabc\n")
	if res, err := b.Apply(Tx{Actor: 2, Base: 1, Changes: same, HeadOnly: true}); err != nil || res.Stale || res.Rev != 1 || b.Snapshot() != head {
		t.Fatalf("empty at the head: %+v, %v", res, err)
	}
	if res, err := b.Apply(Tx{Actor: 2, Base: 0, Changes: zzWhole(t, "abc\n", "abc\n"), HeadOnly: true}); err != nil || !res.Stale || b.Snapshot() != head {
		t.Fatalf("empty behind the head: %+v, %v", res, err)
	}
}

// Guard (randomized, slow, for -race): merges computed from the whole text
// and submitted head-only, against typing from old bases, per-actor undo
// submitted the way package history does it (the inverse of an own entry,
// rebased like any edit), and markers added and removed all the while.
//
//   - every merge entry is exactly its merge of the text before it;
//   - Stale is reported exactly for the merges that are not in the log;
//   - subscribers see each applied merge once, with Before one revision
//     behind After, and nothing for a refused one;
//   - a reader that loads snapshots at any moment never sees a merge joined
//     with anything: the newest entry of a snapshot, if a merge, explains
//     the snapshot's whole text;
//   - every marker that survives is where the log puts it.
func TestZZReviewHeadOnlyRandomInterleavings(t *testing.T) {
	if testing.Short() {
		t.Skip("slow randomized test")
	}
	const (
		human, undoer, agent = ActorID(1), ActorID(3), ActorID(9)
		mergers, typists     = 3, 3
		rounds               = 250
	)
	b := New(rope.FromString("first line\nsecond line\nthird line\n"), Options{})
	var bad atomic.Value
	fail := func(f string, a ...any) { bad.CompareAndSwap(nil, fmt.Sprintf(f, a...)) }
	var published, applied, stale, attempts atomic.Int64
	defer b.Subscribe(func(ev Event) {
		if ev.After.Rev() != ev.Before.Rev()+1 || ev.Entry.Rev != ev.After.Rev() {
			fail("event %d: before %d, after %d", ev.Entry.Rev, ev.Before.Rev(), ev.After.Rev())
		}
		if ev.Entry.Actor != agent {
			return
		}
		published.Add(1)
		n, _ := ev.Entry.Note.(int)
		if before := ev.Before.Text().String(); ev.After.Text().String() != zzMerge(before, n) {
			fail("event %d: a merge entry is not its merge of the text before it", ev.Entry.Rev)
		}
	})()

	var workers, readers sync.WaitGroup
	done := make(chan struct{})
	// reader: whatever snapshot is published, a merge at its tip is whole
	readers.Add(1)
	go func() {
		defer readers.Done()
		for {
			select {
			case <-done:
				return
			default:
			}
			s := b.Snapshot()
			e, ok := s.Entry(s.Rev())
			if !ok || e.Actor != agent {
				continue
			}
			prev, err := s.At(s.Rev() - 1)
			if err != nil {
				fail("%v", err)
				return
			}
			n, _ := e.Note.(int)
			if s.Text().String() != zzMerge(prev.Text().String(), n) {
				fail("a reader saw revision %d, a merge joined with something else", s.Rev())
			}
		}
	}()
	for i := range typists {
		workers.Add(1)
		go func() {
			defer workers.Done()
			r := rand.New(rand.NewPCG(uint64(i), 11))
			for range rounds {
				cur := b.Snapshot()
				base := cur
				if r.IntN(3) == 0 { // typing computed a few revisions ago
					old, err := b.SnapshotAt(cur.Rev() - Rev(r.IntN(int(min(cur.Rev(), 5))+1)))
					if err != nil {
						fail("%v", err)
						return
					}
					base = old
				}
				text := base.Text().String()
				at := r.IntN(len(text) + 1)
				rep := change.Replace{Start: at, End: at, Text: "k"}
				if r.IntN(3) == 0 && at < len(text) {
					rep = change.Replace{Start: at, End: at + 1}
				}
				cs, err := change.New(len(text), rep)
				if err != nil {
					fail("%v", err)
					return
				}
				if _, err := b.Apply(Tx{Actor: human, Base: base.Rev(), Changes: cs}); err != nil {
					fail("typing: %v", err)
				}
			}
		}()
	}
	// undo: the inverse of one of the last entries, by its own actor, rebased
	workers.Add(1)
	go func() {
		defer workers.Done()
		r := rand.New(rand.NewPCG(5, 5))
		for range rounds {
			cur := b.Snapshot()
			if cur.Rev() == 0 {
				continue
			}
			e, _ := cur.Entry(cur.Rev() - Rev(r.IntN(int(min(cur.Rev(), 4)))))
			if e.Actor == agent {
				continue // only the merges carry a merge's note
			}
			if _, err := b.Apply(Tx{Actor: undoer, Base: e.Rev, Changes: e.Inverse, Group: GroupNew}); err != nil {
				fail("undo: %v", err)
			}
		}
	}()
	// markers: added at the head, some removed again
	type made struct {
		rev  Rev
		mark marker.Mark
	}
	var marks []made
	workers.Add(1)
	go func() {
		defer workers.Done()
		r := rand.New(rand.NewPCG(6, 6))
		var live []marker.ID
		for range rounds {
			s := b.Snapshot()
			n := s.Text().Len()
			a, c := r.IntN(n+1), r.IntN(n+1)
			mk, err := b.AddMarker(marker.Spec{Start: min(a, c), End: max(a, c), Stick: marker.Stickiness(r.IntN(4)), OnDelete: marker.OnDelete(r.IntN(2))})
			if err != nil {
				continue // the text moved under the offsets
			}
			if r.IntN(3) == 0 {
				live = append(live, mk.ID)
			} else {
				// AddMarker stamps the head it was added at, which may be
				// later than s: read the stamp back
				rev, st, ok := b.Snapshot().Markers().Stamp(mk.ID)
				if ok {
					marks = append(marks, made{Rev(rev), st})
				}
			}
			if len(live) > 0 && r.IntN(2) == 0 {
				b.RemoveMarker(live[len(live)-1])
				live = live[:len(live)-1]
			}
		}
	}()
	for i := range mergers {
		workers.Add(1)
		go func() {
			defer workers.Done()
			turn := b.BeginTurn(agent)
			defer b.EndTurn(turn)
			for j := range rounds {
				n := 1 + i*rounds + j
				cur := b.Snapshot()
				text := cur.Text().String()
				tx := Tx{Actor: agent, Base: cur.Rev(), Changes: zzWhole(t, text, zzMerge(text, n)), Note: n, HeadOnly: true}
				if j%2 == 0 {
					tx.Turn = turn
				}
				attempts.Add(1)
				res, err := b.Apply(tx)
				switch {
				case err != nil:
					fail("merge: %v", err)
				case res.Stale:
					stale.Add(1)
					if !res.Applied.IsEmpty() || res.Rev <= cur.Rev() || len(res.Conflicts) > 0 {
						fail("stale: %+v at base %d", res, cur.Rev())
					}
				default:
					applied.Add(1)
					if res.Rev != cur.Rev()+1 || res.Applied.IsEmpty() || len(res.Conflicts) > 0 {
						fail("applied: %+v at base %d", res, cur.Rev())
					}
					if e, ok := b.Snapshot().Entry(res.Rev); !ok || e.Note != any(n) {
						fail("revision %d is not the merge reported applied there", res.Rev)
					}
				}
			}
		}()
	}
	workers.Wait()
	close(done)
	readers.Wait()
	if msg := bad.Load(); msg != nil {
		t.Fatal(msg)
	}
	if applied.Load()+stale.Load() != attempts.Load() || published.Load() != applied.Load() {
		t.Fatalf("%d attempts: %d applied, %d stale, %d published", attempts.Load(), applied.Load(), stale.Load(), published.Load())
	}
	if applied.Load() == 0 || stale.Load() == 0 {
		t.Fatalf("the test did not exercise both outcomes: %d applied, %d stale", applied.Load(), stale.Load())
	}
	s := b.Snapshot()
	zzCheckMergeEntries(t, s, agent, int(applied.Load()))
	for _, m := range marks {
		want, ok := m.mark, true
		for e := range s.Entries(m.rev) {
			want = want.Map(e.Changes)
		}
		got, found := s.Marker(m.mark.ID)
		if found != ok || ok && got != want {
			t.Fatalf("marker %d stamped at %d: %+v (%v), the log says %+v (%v)", m.mark.ID, m.rev, got, found, want, ok)
		}
	}
	t.Logf("%d applied, %d stale, %d markers checked, head %d", applied.Load(), stale.Load(), len(marks), s.Rev())
}
