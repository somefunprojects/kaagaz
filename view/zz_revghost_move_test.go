package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/marker"
)

// rev-ghost: a comment over several lines (a draft, R56b) and a move of
// one of its lines. After the move, the comment is on exactly the text it
// was made on, or detached; never on other text (R84). Undo brings it back.
func TestRevGhostMoveInsideMultiLineComment(t *testing.T) {
	for _, c := range []struct {
		cmd, before string
		on          [2]int
	}{
		{"edit.moveLineDown", "aa\nbb|\ncc\ndd\n", [2]int{0, 8}},  // middle line down: last line of the range jumps up
		{"edit.moveLineUp", "aa\nbb|\ncc\ndd\n", [2]int{0, 8}},    // middle line up: first line of the range jumps down
		{"edit.moveLineUp", "aa\nbb|\ncc\ndd\n", [2]int{0, 5}},    // the range is the moved line and the one jumped over
		{"edit.moveLineDown", "aa\nbb|\ncc\ndd\n", [2]int{3, 8}},  // likewise, down
		{"edit.moveLineDown", "aa|\nbb\ncc\ndd\n", [2]int{3, 11}}, // range starts on the line jumped over
		{"edit.moveLineUp", "aa\nbb\ncc|\ndd\n", [2]int{0, 5}},    // range ends on the line jumped over
	} {
		x := lineHarness(t, "", c.before)
		mk, err := x.doc.Buf.AddMarker(marker.Spec{Start: c.on[0], End: c.on[1], Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse})
		if err != nil {
			t.Fatal(err)
		}
		quote := x.text()[c.on[0]:c.on[1]]
		check := func(when string, wantAttached bool) {
			t.Helper()
			s := x.doc.Buf.Snapshot()
			m, _ := s.Marker(mk.ID)
			got := s.Text().Slice(m.Start, m.End).String()
			if !m.Deleted && got != quote {
				t.Errorf("%s %q (comment on %q), %s: attached to %q in %q (R84: wrong text)", c.cmd, c.before, quote, when, got, s.Text().String())
			}
			if wantAttached && (m.Deleted || got != quote) {
				t.Errorf("%s %q (comment on %q), %s: not back (%+v)", c.cmd, c.before, quote, when, m)
			}
		}
		x.ed.Exec(x.host, c.cmd, Args{})
		check("moved", false)
		x.do("edit.undo")
		check("undone", true)
		x.do("edit.redo")
		check("redone", false)
	}
}

// Manager's (b): a comment on an empty line that a move takes to the
// file's end shows detached; undo of that move brings it back on its line.
func TestRevGhostEmptyLineToEndUndo(t *testing.T) {
	x := lineHarness(t, "", "aa\n\nbb|")
	mk, err := x.doc.Buf.AddMarker(marker.Spec{Start: 3, End: 3, Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse})
	if err != nil {
		t.Fatal(err)
	}
	x.ed.Exec(x.host, "edit.moveLineUp", Args{})
	s := x.doc.Buf.Snapshot()
	m, _ := s.Marker(mk.ID)
	if !m.Deleted && !(m.Start == m.End && m.Start == s.Text().Len()) {
		t.Errorf("moved: %q marker %+v: the empty line's comment is now on another line (want detached, as admitted)", s.Text().String(), m)
	}
	x.do("edit.redo")
	x.do("edit.undo")
	x.do("edit.undo")
	s = x.doc.Buf.Snapshot()
	m, _ = s.Marker(mk.ID)
	if s.Text().String() != "aa\n\nbb" || m.Deleted || m.Start != 3 || m.End != 3 {
		t.Errorf("undone: %q marker %+v, want attached at 3 (the empty line)", s.Text().String(), m)
	}
}

// Manager's (a): the refusal at the empty last line names the comment's
// line. A comment over several lines ends at the text's end.
func TestRevGhostRefusalNamesCommentLine(t *testing.T) {
	x := lineHarness(t, "", "aa|\nbb\ncc\n")
	// a draft over "bb\ncc\n", ending at the text's end (line 4, empty)
	if _, err := x.doc.Buf.AddMarker(marker.Spec{Start: 3, End: 9, Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		x.ed.Exec(x.host, "edit.moveLineDown", Args{})
	}
	s := x.doc.Buf.Snapshot()
	for id := range s.Markers().Layer(marker.LayerComment) {
		m, _ := s.Marker(id)
		if got := s.Text().Slice(m.Start, m.End).String(); !m.Deleted && got != "bb\ncc\n" {
			t.Errorf("after moves %q: the draft on %q is attached to %q", s.Text().String(), "bb\ncc\n", got)
		}
	}
	if x.ed.msg != "" && !contains(x.ed.msg, "line 2") && !contains(x.ed.msg, "line 3") {
		t.Errorf("refusal %q does not name the comment's line (2 or 3)", x.ed.msg)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestRevGhostRefusalEmptyLastLine(t *testing.T) {
	for _, c := range []struct {
		before string
		at     [2]int
		line   string
	}{
		{"aa|\n", [2]int{3, 3}, "line 2"},
		{"xx\naa|\n", [2]int{3, 6}, "line 2"}, // a range over "aa\n" (line 2) ending at the text's end
	} {
		x := lineHarness(t, "", c.before)
		if _, err := x.doc.Buf.AddMarker(marker.Spec{Start: c.at[0], End: c.at[1], Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse}); err != nil {
			t.Fatal(err)
		}
		before := x.text()
		x.ed.Exec(x.host, "edit.moveLineDown", Args{})
		s := x.doc.Buf.Snapshot()
		m, _ := s.Marker(2)
		got := s.Text().Slice(m.Start, m.End).String()
		if x.text() == before {
			if !contains(x.ed.msg, c.line) {
				t.Errorf("%q: refused with %q, want it to name %s", c.before, x.ed.msg, c.line)
			}
		} else if !m.Deleted && got != before[c.at[0]:c.at[1]] {
			t.Errorf("%q: moved to %q, comment on %q now on %q", c.before, x.text(), before[c.at[0]:c.at[1]], got)
		}
	}
}
