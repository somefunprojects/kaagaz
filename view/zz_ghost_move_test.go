package view

import (
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/text/marker"
)

// b-ghost (retires R90(4)): move line up and down carries the comments on
// the moved lines and on the line jumped over; held, the key keeps moving;
// undo puts every anchor back. Replaces TestLineMoveRefusedOverComment.
func TestGhostMoveCarriesComments(t *testing.T) {
	spec := func(s, e int) marker.Spec {
		return marker.Spec{Start: s, End: e, Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse}
	}
	for _, c := range []struct {
		cmd, before string
		on          [][2]int // the markers
		presses     int
		after       string
	}{
		{"edit.moveLineDown", "aa|\nbb\ncc\n", [][2]int{{3, 5}}, 1, "bb\naa|\ncc\n"},                       // the line jumped over
		{"edit.moveLineUp", "aa\nbb|\ncc\n", [][2]int{{0, 2}}, 1, "bb|\naa\ncc\n"},                         // likewise, above
		{"edit.moveLineDown", "a|\nb\nc\nd|\ne\nf\n", [][2]int{{8, 9}, {2, 3}}, 1, "b\na|\nc\ne\nd|\nf\n"}, // two cursors, each neighbour
		{"edit.moveLineDown", "aa\nbb|\ncc\n", [][2]int{{3, 5}}, 1, "aa\ncc\nbb|\n"},                       // on the moved line
		{"edit.moveLineUp", "aa\nbb\ncc|", [][2]int{{6, 8}, {3, 5}}, 1, "aa\ncc|\nbb"},                     // the last line without a break
		{"edit.moveLineUp", "aa\nbb\ncc\ndd|\n", [][2]int{{0, 2}, {3, 5}, {6, 8}}, 3, "dd|\naa\nbb\ncc\n"}, // a held key, every line jumped commented
		{"edit.moveLineDown", "ü1|\né2\n😀3\n", [][2]int{{0, 3}, {4, 7}}, 2, "é2\n😀3\nü1|\n"},               // non-ASCII, held
		{"edit.moveLineUp", "a\r\nb\r\nc|\r\n", [][2]int{{0, 1}, {3, 4}}, 2, "c|\r\na\r\nb\r\n"},           // CRLF
	} {
		x := lineHarness(t, "", c.before)
		var ids []marker.ID
		var quotes []string
		for _, on := range c.on {
			mk, err := x.doc.Buf.AddMarker(spec(on[0], on[1]))
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, mk.ID)
			quotes = append(quotes, x.text()[on[0]:on[1]])
		}
		check := func(when string) {
			s := x.doc.Buf.Snapshot()
			for i, id := range ids {
				m, _ := s.Marker(id)
				if m.Deleted || s.Text().Slice(m.Start, m.End).String() != quotes[i] {
					t.Errorf("%s %q, %s: the comment on %q is %+v in %q", c.cmd, c.before, when, quotes[i], m, s.Text().String())
				}
			}
		}
		for range c.presses {
			x.ed.Exec(x.host, c.cmd, Args{})
		}
		if got := x.marked(); got != c.after {
			t.Errorf("%s on %q: got %q, want %q (msg %q)", c.cmd, c.before, got, c.after, x.ed.msg)
		}
		check("moved")
		for range c.presses {
			x.do("edit.undo")
		}
		if got := x.marked(); got != c.before {
			t.Errorf("%s on %q: undone, got %q", c.cmd, c.before, got)
		}
		check("undone")
	}
}

// Duplicate and copy line: the copy carries no comment; the original keeps
// its own.
func TestGhostCopyLineCarriesNone(t *testing.T) {
	for cmd, at := range map[string]int{"edit.copyLineDown": 3, "edit.copyLineUp": 6} { // up: the copy goes above

		x := lineHarness(t, "", "aa\nbb|\ncc\n")
		mk, _ := x.doc.Buf.AddMarker(marker.Spec{Start: 3, End: 5, Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse})
		x.ed.Exec(x.host, cmd, Args{})
		s := x.doc.Buf.Snapshot()
		m, _ := s.Marker(mk.ID)
		if s.Text().String() != "aa\nbb\nbb\ncc\n" || m.Deleted || m.Start != at || m.End != at+2 {
			t.Errorf("%s: %q, marker %+v", cmd, s.Text().String(), m)
		}
	}
}

// Fix round 1 (manager's ruling): a comment over moved lines and lines that
// stay is refused, naming its own first line; held, the key repeats the
// refusal; nothing half-applies for any caret. An empty line's comment
// whose line goes to the text's end is detached, and undo brings it back.
func TestGhostMoveStraddleRefused(t *testing.T) {
	spec := func(s, e int) marker.Spec {
		return marker.Spec{Start: s, End: e, Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse}
	}
	for _, c := range []struct {
		cmd, before string
		on          [2]int
		line        int // 1-based, in the sentence
	}{
		{"edit.moveLineUp", "aa\nbb|\ncc\n", [2]int{0, 5}, 1},             // the jumped line and the block's first line
		{"edit.moveLineDown", "aa\nbb|\ncc\n", [2]int{3, 8}, 2},           // the block and the jumped line below
		{"edit.moveLineDown", "aa|\nbb\ncc\n", [2]int{1, 4}, 1},           // the block's end and the jumped line's start
		{"edit.moveLineUp", "aa\nbb\ncc|\n", [2]int{4, 7}, 2},             // from inside the jumped line into the block
		{"edit.moveLineDown", "aa|\nbb\ncc\ndd|\nee\n", [2]int{9, 14}, 4}, // the second caret's: nothing moves
		{"edit.moveLineUp", "a\r\nb|\r\nc\r\n", [2]int{0, 4}, 1},          // CRLF
		{"edit.moveLineUp", "aa\nbb\ncc|", [2]int{3, 8}, 2},               // the last line without a break
	} {
		x := lineHarness(t, "", c.before)
		mk, err := x.doc.Buf.AddMarker(spec(c.on[0], c.on[1]))
		if err != nil {
			t.Fatal(err)
		}
		for range 3 { // held
			x.ed.Exec(x.host, c.cmd, Args{})
		}
		want := fmt.Sprintf("Cannot move line %d: line has a comment", c.line)
		u, _ := x.doc.Hist.Groups(Human)
		m, _ := x.doc.Buf.Snapshot().Marker(mk.ID)
		if x.marked() != c.before || len(u) != 0 || x.ed.msg != want || m.Deleted || m.Start != c.on[0] || m.End != c.on[1] {
			t.Errorf("%s %q on %v: %q, %d undo steps, msg %q (want %q), marker %+v", c.cmd, c.before, c.on, x.marked(), len(u), x.ed.msg, want, m)
		}
	}
}

func TestGhostMoveEmptyLineComments(t *testing.T) {
	for _, c := range []struct {
		cmd, before string
		on          [2]int
		wantDel     bool
	}{
		{"edit.moveLineDown", "|\naa\nbb\n", [2]int{0, 1}, false}, // the empty first line moves down: its break goes with it
		{"edit.moveLineUp", "aa\n|\nbb\n", [2]int{3, 4}, false},   // likewise, up
		{"edit.moveLineUp", "aa\n\nbb|", [2]int{3, 4}, true},      // the last line up past it: it goes to the end, detached
	} {
		x := lineHarness(t, "", c.before)
		mk, _ := x.doc.Buf.AddMarker(marker.Spec{Start: c.on[0], End: c.on[1], Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse})
		x.ed.Exec(x.host, c.cmd, Args{})
		s := x.doc.Buf.Snapshot()
		m, _ := s.Marker(mk.ID)
		onEmpty := !m.Deleted && s.Text().Slice(m.Start, m.End).String() == "\n" && s.Text().LineStart(s.Text().OffsetToPoint(m.Start).Line) == m.Start
		if c.wantDel && !m.Deleted || !c.wantDel && !onEmpty {
			t.Errorf("%s %q: %q marker %+v", c.cmd, c.before, s.Text().String(), m)
		}
		x.do("edit.undo")
		m, _ = x.doc.Buf.Snapshot().Marker(mk.ID)
		if x.marked() != c.before || m.Deleted || m.Start != c.on[0] || m.End != c.on[1] {
			t.Errorf("%s %q undone: %q marker %+v", c.cmd, c.before, x.marked(), m)
		}
	}
}
