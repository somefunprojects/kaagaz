package buffer

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// TestMarkersThroughLog checks M1 at the buffer level: every marker, found
// by ID in any snapshot, is its creation stamp mapped through the log entry
// by entry; Len counts the markers; and Resolve maps stamped positions the
// same way.
func TestMarkersThroughLog(t *testing.T) {
	for seed := range 60 {
		r := rand.New(rand.NewPCG(uint64(seed), 3))
		b := New(rope.FromString(randText(r, 30)), Options{})
		type made struct {
			rev  Rev
			mark marker.Mark
			snap int // index of the first snapshot that has it
		}
		var marks []made
		var stamps []Stamped
		var snaps []*Snapshot
		for step := range 120 {
			s := b.Snapshot()
			text := s.Text().String()
			switch r.IntN(4) {
			case 0:
				a, c := runeOff(r, text, 0), runeOff(r, text, 0)
				spec := marker.Spec{Start: min(a, c), End: max(a, c), Layer: marker.Layer(r.IntN(2)),
					Stick: marker.Stickiness(r.IntN(4)), OnDelete: marker.OnDelete(r.IntN(2))}
				mk, err := b.AddMarker(spec)
				if err != nil {
					t.Fatal(err)
				}
				marks = append(marks, made{s.Rev(), mk, len(snaps)})
				stamps = append(stamps, Stamped{s.Rev(), runeOff(r, text, 0), rope.Bias(r.IntN(2))})
			default:
				base := Rev(r.IntN(int(s.Rev()) + 1))
				bs, _ := b.SnapshotAt(base)
				if _, err := b.Apply(Tx{Base: base, Changes: randSet(r, bs.Text().String())}); err != nil {
					t.Fatal(err)
				}
			}
			snaps = append(snaps, b.Snapshot())
			// Check a random snapshot taken so far.
			si := r.IntN(len(snaps))
			sn := snaps[si]
			n := 0
			for _, m := range marks {
				if m.snap > si {
					continue // added after this snapshot
				}
				want := m.mark
				for e := range sn.Entries(m.rev) {
					want = want.Through(e.Step()) // b-ghost: through the entry, ghosts and all
				}
				got, ok := sn.Marker(m.mark.ID)
				if !ok || got != want.Plain() {
					t.Fatalf("seed %d step %d: marker %d in rev %d: got %+v,%v want %+v", seed, step, m.mark.ID, sn.Rev(), got, ok, want)
				}
				n++
			}
			if n != sn.Markers().Len() {
				t.Fatalf("seed %d step %d: %d live markers, set has %d", seed, step, n, sn.Markers().Len())
			}
			for _, p := range stamps {
				if p.Rev > sn.Rev() {
					continue
				}
				want := p.Off
				for e := range sn.Entries(p.Rev) {
					want, _ = e.Changes.MapPos(want, p.Bias, change.Simple)
				}
				if got, err := sn.Resolve(p); err != nil || got != want {
					t.Fatalf("seed %d step %d: Resolve(%+v) = %d, %v; want %d", seed, step, p, got, err, want)
				}
			}
		}
	}
}

func TestMarkerAPI(t *testing.T) {
	b := New(rope.FromString("héllo"), Options{})
	if _, err := b.AddMarker(marker.Spec{Start: 2, End: 3}); !errors.Is(err, ErrOffset) {
		t.Errorf("marker inside a rune: %v", err)
	}
	if _, err := b.AddMarker(marker.Spec{Start: 3, End: 9}); !errors.Is(err, ErrOffset) {
		t.Errorf("marker past the end: %v", err)
	}
	if _, err := b.AddMarker(marker.Spec{Start: 0, End: 1, Stick: 9}); !errors.Is(err, marker.ErrSpec) {
		t.Errorf("bad stickiness: %v", err)
	}
	mk, err := b.AddMarker(marker.Spec{Start: 1, End: 3, OnDelete: marker.Collapse})
	if err != nil {
		t.Fatal(err)
	}
	before := b.Snapshot()
	if _, err := b.Apply(Tx{Changes: mustSet(t, 6, change.Replace{Start: 0, End: 4, Text: "J"})}); err != nil {
		t.Fatal(err)
	}
	got, ok := b.Snapshot().Marker(mk.ID)
	if !ok || got.Start != 0 || got.End != 0 || !got.Deleted {
		t.Errorf("collapsed comment: %+v %v", got, ok)
	}
	if old, _ := before.Marker(mk.ID); old != mk {
		t.Errorf("old snapshot's marker changed: %+v", old)
	}
	if !b.RemoveMarker(mk.ID) || b.RemoveMarker(mk.ID) {
		t.Error("RemoveMarker")
	}
	if _, ok := b.Snapshot().Marker(mk.ID); ok {
		t.Error("removed marker still found")
	}
}

// TestEventsOrdered checks that subscribers see every entry once, in log
// order, each event's Before being the previous event's After, under
// concurrent writers; and that cancel stops delivery.
func TestEventsOrdered(t *testing.T) {
	b := New(rope.FromString(""), Options{})
	var got []Rev
	var prev *Snapshot = b.Snapshot()
	bad := false
	cancel := b.Subscribe(func(ev Event) {
		if ev.Before != prev || ev.After.Rev() != ev.Entry.Rev || ev.After.Rev() > b.Snapshot().Rev() {
			bad = true
		}
		prev = ev.After
		got = append(got, ev.Entry.Rev)
	})
	var wg sync.WaitGroup
	for a := range 4 {
		wg.Go(func() {
			for range 200 {
				s := b.Snapshot()
				cs, _ := change.New(s.Text().Len(), change.Replace{Start: 0, End: 0, Text: fmt.Sprint(a)})
				if _, err := b.Apply(Tx{Actor: ActorID(a), Base: s.Rev(), Changes: cs}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	cancel()
	cancel()
	if bad || len(got) != 800 || !slices.IsSorted(got) || got[0] != 1 {
		t.Fatalf("events: bad=%v n=%d sorted=%v", bad, len(got), slices.IsSorted(got))
	}
	cs, _ := change.New(800, change.Replace{Start: 0, End: 0, Text: "z"})
	b.Apply(Tx{Base: 800, Changes: cs})
	if len(got) != 800 {
		t.Error("cancelled subscriber still called")
	}
}

// TestRestamp checks that markers are re-stamped in the background after
// restampEvery entries, so finding one by ID walks only the entries since,
// and that the answer is unchanged.
func TestRestamp(t *testing.T) {
	b := New(rope.FromString("0123456789"), Options{})
	mk, _ := b.AddMarker(marker.Spec{Start: 5, End: 7})
	for i := range restampEvery + 10 {
		s := b.Snapshot()
		b.Apply(Tx{Base: s.Rev(), Changes: mustSet(t, s.Text().Len(), change.Replace{Start: i % 3, End: i % 3, Text: "x"})})
	}
	// The re-stamp runs in the background. Wait for it with no clock: one
	// that never happens shows as the test binary's timeout.
	for {
		rev, _, _ := b.Snapshot().Markers().Stamp(mk.ID)
		if rev >= restampEvery {
			break
		}
		time.Sleep(time.Millisecond)
	}
	got, ok := b.Snapshot().Marker(mk.ID)
	n := restampEvery + 10
	if !ok || got.Start != 5+n || got.End != 7+n {
		t.Fatalf("after re-stamp: %+v %v", got, ok)
	}
}

// TestRestampKeepsAnswers pins that re-stamping changes no answer: many
// markers of every stickiness and on-delete mode, under random edits (some
// deleting whole markers), undos and redos of earlier entries, stale
// rebased edits, adds and removes, past several re-stamps, are each found by ID
// exactly where their creation stamp, mapped entry by entry, puts them, in
// the head and in snapshots kept from before each re-stamp; removed
// markers stay gone and Len counts the rest.
func TestRestampKeepsAnswers(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 9))
	b := New(rope.FromString(randText(r, 200)), Options{})
	type made struct {
		rev  Rev
		mark marker.Mark
	}
	var marks []made
	removed := map[marker.ID]bool{}
	var kept []*Snapshot
	check := func(sn *Snapshot, where string) {
		n := 0
		for _, m := range marks {
			if m.rev > sn.Rev() {
				continue
			}
			got, ok := sn.Marker(m.mark.ID)
			if _, _, had := sn.Markers().Stamp(m.mark.ID); !had {
				if ok {
					t.Fatalf("%s: marker %d not in the set but found", where, m.mark.ID)
				}
				continue
			}
			want := m.mark
			for e := range sn.Entries(m.rev) {
				want = want.Through(e.Step()) // b-ghost: through the entry, ghosts and all
			}
			if !ok || got != want.Plain() {
				t.Fatalf("%s: marker %d: got %+v,%v want %+v", where, m.mark.ID, got, ok, want)
			}
			n++
		}
		if n != sn.Markers().Len() {
			t.Fatalf("%s: %d markers found, Len %d", where, n, sn.Markers().Len())
		}
	}
	for i := range 12*restampEvery + 100 {
		s := b.Snapshot()
		text := s.Text().String()
		switch {
		case i%50 == 0:
			a, c := runeOff(r, text, 0), runeOff(r, text, 0)
			mk, err := b.AddMarker(marker.Spec{Start: min(a, c), End: max(a, c),
				Stick: marker.Stickiness(r.IntN(4)), OnDelete: []marker.OnDelete{marker.Shrink, marker.Collapse}[r.IntN(2)]})
			if err != nil {
				t.Fatal(err)
			}
			marks = append(marks, made{s.Rev(), mk})
		case i%97 == 0 && len(marks) > 0:
			id := marks[r.IntN(len(marks))].mark.ID
			if b.RemoveMarker(id) == removed[id] {
				t.Fatalf("RemoveMarker(%d) with removed=%v", id, removed[id])
			}
			removed[id] = true
		case i%7 == 0 && s.Rev() > 0:
			// Undo or redo: an earlier entry's inverse (or its change again),
			// submitted against that entry's revision and rebased to the head.
			e, _ := s.Entry(Rev(1 + r.IntN(int(s.Rev()))))
			tx := Tx{Base: e.Rev, Changes: e.Inverse, Group: GroupNew}
			if r.IntN(2) == 0 {
				tx = Tx{Base: e.Rev - 1, Changes: e.Changes}
			}
			if _, err := b.Apply(tx); err != nil {
				t.Fatal(err)
			}
		case i%5 == 0:
			// A stale edit, rebased.
			base := Rev(r.IntN(int(s.Rev()) + 1))
			bs, _ := b.SnapshotAt(base)
			if _, err := b.Apply(Tx{Actor: 2, Base: base, Changes: randSet(r, bs.Text().String())}); err != nil {
				t.Fatal(err)
			}
		default:
			if _, err := b.Apply(Tx{Base: s.Rev(), Changes: randSet(r, text)}); err != nil {
				t.Fatal(err)
			}
		}
		if i%restampEvery == restampEvery-1 {
			kept = append(kept, b.Snapshot())
		}
	}
	for b.restamping.Load() {
		time.Sleep(time.Millisecond)
	}
	head := b.Snapshot()
	if rev, _, ok := head.Markers().Stamp(marks[0].mark.ID); ok && rev < restampEvery {
		t.Fatalf("no re-stamp ran: first marker stamped at %d", rev)
	}
	check(head, "head")
	for k, sn := range kept {
		check(sn, fmt.Sprintf("snapshot %d", k))
	}
}
