package reviewdoc

import "testing"

// R25a carries a tick from base A to base B when Content, Old and New all
// match. The person then takes the tick back in B. When the base moves back
// to A (a branch switch, or a fetch undone), A's own stored mark of the very
// same item was never touched: the item shows reviewed again. The person's
// un-tick is lost and the pane claims a review they withdrew.
func TestZZMB2UnmarkInMovedScopeResurrectsOnMoveBack(t *testing.T) {
	baseA := tree{"a.go": []byte("package p\n\nfunc A() int { return 1 }\n"), "x.go": []byte("package p\n\nvar X = 1\n")}
	baseB := tree{"a.go": []byte("package p\n\nfunc A() int { return 1 }\n"), "x.go": []byte("package p\n\nvar X = 5\n")}
	target := tree{"a.go": []byte("package p\n\nfunc A() int { return 2 }\n"), "x.go": []byte("package p\n\nvar X = 9\n")}

	store := NewMemStore()
	s, err := Open(store, build(t, synth(t, "A", baseA, target)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	itemOf := func(path string) *Item {
		t.Helper()
		for _, it := range s.Doc().Items {
			if it.NewPath == path {
				return it
			}
		}
		t.Fatalf("no item %s in scope %s", path, s.Doc().Scope)
		return nil
	}
	if err := s.Mark(itemOf("a.go").Content); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(build(t, synth(t, "B", baseB, target))); err != nil {
		t.Fatal(err)
	}
	if got := itemOf("a.go").State; got != Reviewed {
		t.Fatalf("setup: a.go not carried to B: %v", got)
	}
	if err := s.Unmark(itemOf("a.go").Content); err != nil {
		t.Fatal(err)
	}
	if got := itemOf("a.go").State; got == Reviewed {
		t.Fatalf("setup: unmark in B did not take")
	}
	if err := s.Reload(build(t, synth(t, "A", baseA, target))); err != nil {
		t.Fatal(err)
	}
	if got := itemOf("a.go").State; got == Reviewed {
		t.Fatalf("a.go shows Reviewed after moving back to A, though the person removed its tick in B (same content)")
	}
}
