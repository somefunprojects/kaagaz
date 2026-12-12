package reviewdoc

import (
	"testing"
	"time"
)

// R25a: "An untick carries across base moves the same way a tick does", and
// on reopen ticks carry from the most recently written scope (Mark.At). An
// untick made after a reopen (so the session holds no carried sources) leaves
// the prior scope's mark behind; when the current scope then has no marks,
// the next reopen picks that prior scope as the most recent and carries the
// unticked item back as ticked.
func TestZZMB3UntickAfterReopenComesBackOnNextReopen(t *testing.T) {
	base1 := tree{"a.go": []byte("package p\n\nfunc A() int { return 1 }\n")}
	target := tree{"a.go": []byte("package p\n\nfunc A() int { return 2 }\n")}
	store := NewMemStore()
	clock := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

	// Session 1 at base1: tick a.go; the base moves to base2 (same text both sides): the tick carries.
	s1, err := Open(store, build(t, synth(t, "base1", base1, target)), Options{CarryFromStore: true})
	if err != nil {
		t.Fatal(err)
	}
	s1.now = func() time.Time { return clock }
	if err := s1.Mark(s1.Doc().Items[0].Content); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(time.Minute)
	if err := s1.Reload(build(t, synth(t, "base2", base1, target))); err != nil {
		t.Fatal(err)
	}
	if st := s1.Doc().Items[0].State; st != Reviewed {
		t.Fatalf("after move: %v, want Reviewed (carried)", st)
	}

	// Session 2 (reopen) at base2: the tick is there; he unticks it.
	s2, err := Open(store, build(t, synth(t, "base2", base1, target)), Options{CarryFromStore: true})
	if err != nil {
		t.Fatal(err)
	}
	s2.now = func() time.Time { return clock.Add(time.Minute) }
	it := s2.Doc().Items[0]
	if it.State != Reviewed {
		t.Fatalf("reopen at base2: %v, want Reviewed", it.State)
	}
	if err := s2.Unmark(it.Content); err != nil {
		t.Fatal(err)
	}

	// Session 3 (reopen again, base unchanged): the untick must stand.
	s3, err := Open(store, build(t, synth(t, "base2", base1, target)), Options{CarryFromStore: true})
	if err != nil {
		t.Fatal(err)
	}
	if st := s3.Doc().Items[0].State; st == Reviewed {
		t.Fatalf("unticked a.go is ticked again after reopen (carried from %q)", s3.CarriedFrom())
	}
}

// The section box's untick (UnmarkAll) withdraws only the current scope's
// mark, not the carried sources Unmark withdraws; a reopen then carries the
// tick back from the earlier scope.
func TestZZMB3SectionUntickDoesNotCarryAcrossMove(t *testing.T) {
	base1 := tree{"a.go": []byte("package p\n\nfunc A() int { return 1 }\n")}
	target := tree{"a.go": []byte("package p\n\nfunc A() int { return 2 }\n")}
	store := NewMemStore()
	clock := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

	s, err := Open(store, build(t, synth(t, "base1", base1, target)), Options{CarryFromStore: true})
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return clock }
	if err := s.Mark(s.Doc().Items[0].Content); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(time.Minute)
	if err := s.Reload(build(t, synth(t, "base2", base1, target))); err != nil {
		t.Fatal(err)
	}
	it := s.Doc().Items[0]
	if it.State != Reviewed {
		t.Fatalf("after move: %v, want Reviewed (carried)", it.State)
	}
	if n, err := s.UnmarkAll([]ContentID{it.Content}); err != nil || n != 1 {
		t.Fatalf("UnmarkAll = %d, %v", n, err)
	}
	if ms, _ := store.Marks("base1"); len(ms) != 0 {
		t.Errorf("section untick left %d mark(s) in the scope the tick was carried from (Unmark removes them)", len(ms))
	}

	s2, err := Open(store, build(t, synth(t, "base2", base1, target)), Options{CarryFromStore: true})
	if err != nil {
		t.Fatal(err)
	}
	if st := s2.Doc().Items[0].State; st == Reviewed {
		t.Fatalf("section-unticked a.go is ticked again after reopen (carried from %q)", s2.CarriedFrom())
	}
}
