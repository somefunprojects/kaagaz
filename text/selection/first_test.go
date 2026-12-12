package selection

import "testing"

// The first range is tracked through sorting and merging like the main one.
func TestFirstThroughNormalize(t *testing.T) {
	s, err := NewFirst(2, 1, Caret(9), Caret(5), Caret(1))
	if err != nil {
		t.Fatal(err)
	}
	if s.First() != Caret(5) || s.Main() != Caret(1) {
		t.Fatalf("first %v main %v", s.First(), s.Main())
	}
	// the first merges into the range before it
	s, _ = NewFirst(0, 1, Range{Anchor: 0, Head: 4}, Caret(4), Caret(8))
	if s.First() != (Range{Anchor: 0, Head: 4}) || len(s.Ranges()) != 2 {
		t.Fatalf("merged first %v in %v", s.First(), s.Ranges())
	}
	if n, _ := New(1, Caret(3), Caret(1)); n.FirstIndex() != n.MainIndex() {
		t.Fatal("New: the first is the main range")
	}
	if _, err := NewFirst(0, 2, Caret(1), Caret(2)); err == nil {
		t.Fatal("first out of range accepted")
	}
}
