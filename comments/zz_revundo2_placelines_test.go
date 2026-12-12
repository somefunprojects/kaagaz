package comments

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/rope"
)

// Reviewer (rev-undo2). The buffer keeps CRLF raw (buffer.Format.EOL only
// says what to insert). An excerpt bound at a file's last line with no
// newline ("x = 1") is found again in LF text once the person ends that
// line ("x = 1\n"); in a CRLF file the same act gives "x = 1\r\n", and
// PlaceLines' line-end check (text[e] == '\n') rejects the '\r': the
// excerpt goes Gone in CRLF files only.
func TestZZRevUndo2PlaceLinesCRLFLastLine(t *testing.T) {
	an, err := MakeAnchor(rope.FromString("a\r\nx = 1"), 3, 8, 0)
	if err != nil {
		t.Fatal(err)
	}
	an.Prefix, an.Suffix = "", ""
	if _, _, _, ok := PlaceLines("a\nx = 1\n", an); !ok {
		t.Fatal("setup: LF control not found")
	}
	s, _, reason, ok := PlaceLines("a\r\nx = 1\r\n", an)
	if !ok || s != 3 {
		t.Fatalf("CRLF: %q not found as a whole line in %q (%v); LF finds it", an.Quote, "a\r\nx = 1\r\n", reason)
	}
}

// Held checks (pass): empty-line quote, last line without newline, CRLF
// whole lines.
func TestZZRevUndo2PlaceLinesHeld(t *testing.T) {
	cases := []struct {
		before     string
		start, end int
		after      string
		ok         bool
		want       int
	}{
		{"a\n\nb\n", 2, 3, "a\nb\n\n", true, 4},      // empty line: one whole-line "\n"
		{"a\n\nb\n", 2, 3, "a\n\n\nb\n", false, 0},   // two empty lines: ambiguous
		{"a\n\nb\n", 2, 3, "a\nb\n", false, 0},       // no empty line ("\n" inside "a\n" is not a line)
		{"a\r\nx\r\n", 3, 6, "x\r\nxx\r\n", true, 0}, // CRLF whole lines
		{"a\r\nx\r\n", 3, 6, "xx\r\n", false, 0},
		{"a\nkey", 2, 5, "a\nkey", true, 2},
		{"a\nkey", 2, 5, "a\nkey\n", true, 2},
	}
	for _, c := range cases {
		an, err := MakeAnchor(rope.FromString(c.before), c.start, c.end, 0)
		if err != nil {
			t.Fatal(err)
		}
		an.Prefix, an.Suffix = "", ""
		s, _, reason, ok := PlaceLines(c.after, an)
		if ok != c.ok || (ok && s != c.want) {
			t.Errorf("%q in %q: got %d %v %v, want %v %d", an.Quote, c.after, s, reason, ok, c.ok, c.want)
		}
	}
}
