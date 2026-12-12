package reviewcomp

import "testing"

// The rows of a block of removed lines are bytes of the base file: a range
// of rows is found there, and refused where the rows are not those bytes.
func TestBaseBlockRows(t *testing.T) {
	base := "a\nold 1\nold 2\nz\n"
	b := BaseBlock{Text: []byte(base), Start: 2, End: 2 + len("old 1\nold 2\n"), Rows: []string{"old 1", "old 2"}}
	s, e, f, l, ok := b.RowRange(1, 1)
	if !ok || base[s:e] != "old 2\n" || f != 2 || l != 2 {
		t.Fatalf("row 1: %d %d lines %d-%d %v", s, e, f, l, ok)
	}
	s, e, f, l, ok = b.RowRange(0, 1)
	if !ok || base[s:e] != "old 1\nold 2\n" || f != 1 || l != 2 {
		t.Fatalf("rows 0-1: %d %d lines %d-%d %v", s, e, f, l, ok)
	}
	if _, _, _, _, ok := b.RowRange(0, 2); ok {
		t.Fatal("a row the block does not have")
	}
	for off, want := range map[int]int{2: 0, 7: 0, 8: 1, 13: 1} {
		if r, ok := b.RowOf(off); !ok || r != want {
			t.Errorf("RowOf(%d) = %d %v, want %d", off, r, ok, want)
		}
	}
	if _, ok := b.RowOf(14); ok {
		t.Error("a byte after the block is on a row of it")
	}
	moved := b
	moved.Start, moved.End = 0, len("a\nold 1\n")
	if _, _, _, _, ok := moved.RowRange(0, 0); ok {
		t.Fatal("rows that are not the base file's bytes there were accepted")
	}
}
