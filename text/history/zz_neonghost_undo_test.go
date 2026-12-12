package history

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// TestNeonGhostUndoRestoresAfterForeignAlreadyUndidOtherHunk checks that when
// one hunk of a multi-hunk group was already undone by another actor (carry's
// drop[i]), undoing the group still restores the comment on the remaining hunk
// whose deleted text is put back byte for byte.
func TestNeonGhostUndoRestoresAfterForeignAlreadyUndidOtherHunk(t *testing.T) {
	// Text: "aa\nbb\ncc\n" (9 bytes). Comment on "aa" [0, 2).
	buf := buffer.New(rope.FromString("aa\nbb\ncc\n"), buffer.Options{})
	h := New(buf, Options{})
	defer h.Close()

	mk, err := buf.AddMarker(marker.Spec{
		Start: 0, End: 2, Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Actor 1: in one group, delete "aa" [0, 2) and insert "XX" at 9 (end).
	cs1, err := change.New(9,
		change.Replace{Start: 0, End: 2},
		change.Replace{Start: 9, End: 9, Text: "XX"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buf.Apply(buffer.Tx{Actor: 1, Base: 0, Changes: cs1, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}

	// Actor 2: deletes "XX" [7, 9) — the exact inverse of actor 1's second hunk.
	cs2, err := change.New(9, change.Replace{Start: 7, End: 9})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buf.Apply(buffer.Tx{Actor: 2, Base: 1, Changes: cs2, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}

	// Actor 1 undoes: puts "aa" back at [0, 2) byte for byte.
	res, err := h.Undo(1)
	if err != nil || len(res.Conflicts) > 0 {
		t.Fatalf("Undo: res=%+v err=%v", res, err)
	}
	s := buf.Snapshot()
	if got := s.Text().String(); got != "aa\nbb\ncc\n" {
		t.Fatalf("text after undo: %q", got)
	}
	m, _ := s.Marker(mk.ID)
	if m.Deleted || m.Start != 0 || m.End != 2 {
		t.Errorf("comment on restored 'aa': got [%d,%d) del=%v, want [0,2) del=false",
			m.Start, m.End, m.Deleted)
	}
}
