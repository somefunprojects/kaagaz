package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/marker"
)

// TestNeonGhostMoveMultiCursorSharedPrefix checks that moving two cursors down
// over lines that share a prefix (or are identical) carries each jumped-over
// line's comment to its own new position rather than leaving one on the wrong
// line and detaching the other.
func TestNeonGhostMoveMultiCursorSharedPrefix(t *testing.T) {
	spec := func(s, e int) marker.Spec {
		return marker.Spec{Start: s, End: e, Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse}
	}
	// "a\nfoo1\nc\nfoo2\n":
	// line 0: "a"    [0, 1)
	// line 1: "foo1" [2, 6)  -> comment on "foo" [2, 5)
	// line 2: "c"    [7, 8)
	// line 3: "foo2" [9, 13) -> comment on "foo" [9, 12)
	// Move cursors on lines 0 and 2 down -> "foo1\na\nfoo2\nc\n":
	// comment 1 must move to line 0 [0, 3) (on "foo1"),
	// comment 2 must move to line 2 [7, 10) (on "foo2").
	x := lineHarness(t, "", "a|\nfoo1\nc|\nfoo2\n")
	m1, err := x.doc.Buf.AddMarker(spec(2, 5))
	if err != nil {
		t.Fatal(err)
	}
	m2, err := x.doc.Buf.AddMarker(spec(9, 12))
	if err != nil {
		t.Fatal(err)
	}
	if res, _ := x.ed.Exec(x.host, "edit.moveLineDown", Args{}); res != Done {
		t.Fatalf("moveLineDown failed: %v (msg %q)", res, x.ed.msg)
	}
	s := x.doc.Buf.Snapshot()
	if got := s.Text().String(); got != "foo1\na\nfoo2\nc\n" {
		t.Fatalf("text after move: %q", got)
	}
	g1, _ := s.Marker(m1.ID)
	g2, _ := s.Marker(m2.ID)
	if g1.Deleted || g1.Start != 0 || g1.End != 3 {
		t.Errorf("comment on foo1: got [%d,%d) del=%v, want [0,3) del=false (line 0)", g1.Start, g1.End, g1.Deleted)
	}
	if g2.Deleted || g2.Start != 7 || g2.End != 10 {
		t.Errorf("comment on foo2: got [%d,%d) del=%v, want [7,10) del=false (line 2)", g2.Start, g2.End, g2.Deleted)
	}
}

// TestNeonGhostMoveEmptySecondToLastLineDown checks that a comment on an empty
// second-to-last line (whose lineSpec marker covers the final '\n', so
// m.End == text.Len()) does not falsely refuse edit.moveLineDown with a
// message claiming the empty last line has a comment.
func TestNeonGhostMoveEmptySecondToLastLineDown(t *testing.T) {
	// "aa\n\n": line 0 "aa" [0,2), line 1 "" (newline [3,4)), line 2 "" (at 4).
	// Comment is on empty line 1: lineSpec gives [3, 4), m.End == 4 == text.Len().
	// There is NO comment on line 2 (the empty last line).
	x := lineHarness(t, "", "aa\n|\n")
	_, err := x.doc.Buf.AddMarker(marker.Spec{
		Start: 3, End: 4, Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, _ := x.ed.Exec(x.host, "edit.moveLineDown", Args{})
	if res != Done {
		t.Fatalf("moveLineDown on empty line 2 falsely refused: res=%v msg=%q", res, x.ed.msg)
	}
}

// TestNeonGhostMoveExcerptPastEmptyEdge checks that moving a line down past an
// empty line at the bottom of an excerpt window (not the end of the file)
// carries the empty line's comment up with it rather than leaving it on the
// moved line's terminator.
func TestNeonGhostMoveExcerptPastEmptyEdge(t *testing.T) {
	// "aa\nbb\n\ndd\n":
	// line 0: "aa" [0,2)
	// line 1: "bb" [3,5)
	// line 2: ""   [6,7) (empty line, NOT last line of file)
	// line 3: "dd" [7,9)
	doc := NewDocument("aa\nbb\n\ndd\n", buffer.Options{})
	it, _ := excerptOf(t, 1, doc, offOfLine(doc, 2), offOfLine(doc, 3))
	h := newListHarness(t, it)
	ed := h.l.EditorOf(1)
	if ed.win.First != 0 || ed.win.Last != 2 {
		t.Fatalf("premise: window is %d-%d, want 0-2", ed.win.First, ed.win.Last)
	}
	mk, err := doc.Buf.AddMarker(marker.Spec{
		Start: 6, End: 7, Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse,
	})
	if err != nil {
		t.Fatal(err)
	}
	ed.SelectRange(listHost{h.h}, 3, 3)
	if res, _ := ed.Exec(listHost{h.h}, "edit.moveLineDown", Args{}); res != Done {
		t.Fatalf("moveLineDown failed: %v (msg %q)", res, ed.msg)
	}
	s := doc.Buf.Snapshot()
	if got := s.Text().String(); got != "aa\n\nbb\ndd\n" {
		t.Fatalf("text after move: %q", got)
	}
	m, _ := s.Marker(mk.ID)
	// Empty line moved from line 2 to line 1 ([3,4)).
	if m.Deleted || m.Start != 3 || m.End != 4 {
		t.Errorf("comment on jumped-over empty line in excerpt: got [%d,%d) del=%v, want [3,4) del=false",
			m.Start, m.End, m.Deleted)
	}
}
