package reviewdoc

import (
	"testing"
)

func TestMarkCarryAcrossBaseMove(t *testing.T) {
	// Initial base (scope "base1"): a.go and b.go both modified on our branch.
	base1 := tree{
		"a.go": []byte("package p\n\nfunc A() int { return 1 }\n"),
		"b.go": []byte("package p\n\nfunc B() int { return 1 }\n"),
		"c.go": []byte("package p\n\nfunc C() int { return 1 }\n"),
	}
	target := tree{
		"a.go": []byte("package p\n\nfunc A() int { return 2 }\n"),
		"b.go": []byte("package p\n\nfunc B() int { return 99 }\n"),
		"c.go": []byte("package p\n\nfunc C() int { return 2 }\n"),
	}

	store := NewMemStore()
	s, err := Open(store, build(t, synth(t, "base1", base1, target)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	// Tick all three items in base1.
	for _, it := range s.Doc().Items {
		if err := s.Mark(it.Content); err != nil {
			t.Fatalf("Mark %s: %v", it.Header.Title, err)
		}
	}
	if p := s.Doc().Progress(); p.Reviewed != 3 || p.Unreviewed != 0 {
		t.Fatalf("before move: %+v", p)
	}

	// Base moves to "base2":
	// - a.go: base side UNCHANGED, new side UNCHANGED -> tick MUST carry.
	// - b.go: base side CHANGED (1 -> 10), new side UNCHANGED (still 99) -> tick MUST reopen!
	// - c.go: base side UNCHANGED, new side CHANGED (2 -> 3) -> tick MUST reopen!
	base2 := tree{
		"a.go": []byte("package p\n\nfunc A() int { return 1 }\n"),
		"b.go": []byte("package p\n\nfunc B() int { return 10 }\n"),
		"c.go": []byte("package p\n\nfunc C() int { return 1 }\n"),
	}
	target2 := tree{
		"a.go": []byte("package p\n\nfunc A() int { return 2 }\n"),
		"b.go": []byte("package p\n\nfunc B() int { return 99 }\n"),
		"c.go": []byte("package p\n\nfunc C() int { return 3 }\n"),
	}

	if err := s.Reload(build(t, synth(t, "base2", base2, target2))); err != nil {
		t.Fatal(err)
	}
	d := s.Doc()
	if d.Scope != "base2" {
		t.Fatalf("scope = %q, want base2", d.Scope)
	}
	stateOf := func(path string) State {
		t.Helper()
		for _, it := range d.Items {
			if it.NewPath == path {
				return it.State
			}
		}
		t.Fatalf("item %s not found", path)
		return 0
	}
	if got := stateOf("a.go"); got != Reviewed {
		t.Errorf("a.go (unchanged across rebase): state = %v, want Reviewed", got)
	}
	if got := stateOf("b.go"); got != Unreviewed {
		t.Errorf("b.go (base side changed, new side unchanged): state = %v, want Unreviewed (must reopen)", got)
	}
	if got := stateOf("c.go"); got != Unreviewed {
		t.Errorf("c.go (new side changed): state = %v, want Unreviewed (must reopen)", got)
	}

	// Carried mark must be persisted in the store under base2 so a reopen keeps it.
	ms2, err := store.Marks("base2")
	if err != nil {
		t.Fatal(err)
	}
	if len(ms2) != 1 || ms2[0].Scope != "base2" {
		t.Fatalf("stored base2 marks = %+v, want 1 carried mark", ms2)
	}
	// Original base1 marks remain intact.
	ms1, err := store.Marks("base1")
	if err != nil {
		t.Fatal(err)
	}
	if len(ms1) != 3 {
		t.Fatalf("stored base1 marks = %d, want 3", len(ms1))
	}

	// Reopening a fresh session on base2 keeps the carried mark on a.go only.
	s2, err := Open(store, build(t, synth(t, "base2", base2, target2)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if p := s2.Doc().Progress(); p.Reviewed != 1 || p.Unreviewed != 2 {
		t.Fatalf("reopened base2 progress = %+v, want 1 reviewed / 2 unreviewed", p)
	}
}

func TestMarkCarryRejectsFromFoldAndForgedDigests(t *testing.T) {
	base1 := tree{"a.go": []byte("package p\n\nfunc A() int { return 1 }\n")}
	target := tree{"a.go": []byte("package p\n\nfunc A() int { return 2 }\n")}

	// A FromFold mark in base1 must NOT carry into base2.
	store := NewMemStore()
	s, err := Open(store, build(t, synth(t, "base1", base1, target)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	it := s.Doc().Items[0]
	if err := store.Put(Mark{
		Scope: "base1", Content: it.Content, Old: it.Old, New: it.New,
		Place: it.place(), Title: it.Header.Title, Repeat: ContentID{1},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(build(t, synth(t, "base2", base1, target))); err != nil {
		t.Fatal(err)
	}
	if s.Doc().Items[0].State == Reviewed {
		t.Fatal("FromFold mark carried into new scope")
	}

	// A stored mark with mismatched Old digest (forged/corrupt) must NOT carry.
	store2 := NewMemStore()
	s2, err := Open(store2, build(t, synth(t, "base1", base1, target)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	badOld := it.Old
	badOld[0] ^= 0xff
	if err := store2.Put(Mark{
		Scope: "base1", Content: it.Content, Old: badOld, New: it.New,
		Place: it.place(), Title: it.Header.Title,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s2.Reload(build(t, synth(t, "base2", base1, target))); err != nil {
		t.Fatal(err)
	}
	if s2.Doc().Items[0].State == Reviewed {
		t.Fatal("mark with mismatched Old digest carried into new scope")
	}
}
