package ui

// Round-3 reviewer findings for the hover look (2af5c3fba over origin/editor).
// Every test in this file fails on the branch and names what a person meets.

import (
	"strings"
	"testing"
)

// SMALL: hovering a documented Go symbol four lines below a sticky header
// paints a two-row hover box whose bottom row is completely blank.
func TestZZRev3HoverLookShortenedTrailingBlankRow(t *testing.T) {
	t.Run("sig_blank_doc_room_for_2_lines", func(t *testing.T) {
		r, src, band := hlSticky(t)
		// Real gopls hover shape: signature, blank separator line, doc lines.
		// On the 4th line below the sticky band (k=3, room=3*lh), 2 lines fit:
		// paintHover keeps ["func Helper() HVSIG", ""] and draws a 2-row box
		// with an empty bottom row instead of trimming the trailing blank line.
		name, _ := revUnder(t, r, src, band, 3)
		r.shownAt(r.hlAt(src, name), hpText)
		b, _ := paintBoxAt(r, 2, "HV")
		if !b.ok {
			t.Fatal("premise: expected shortened box")
		}
		if len(b.lines) != 1 || b.lines[0] != "func Helper() HVSIG" {
			t.Fatalf("premise: painted lines %q, want only the signature", b.lines)
		}
		if got := r.hlBoxLines(b); got != 1 {
			t.Fatalf("shortened box is %d rows tall for 1 line of text (trailing blank row painted): box=%v lines=%q", got, b.box, b.lines)
		}
	})

	t.Run("three_line_sig_blank_doc_room_for_4_lines", func(t *testing.T) {
		r, src, band := hlSticky(t)
		text := "```go\nfunc Helper(\n\tx int,\n) HVSIG\n```\n\nHVDOC one"
		// Kept by hoverLines: ["func Helper(", "    x int,", ") HVSIG", "", "HVDOC one"] (5 lines).
		// On the 6th line below the sticky band (k=5, room=5*lh), 4 lines fit:
		// the 4th line is the blank separator, leaving a blank bottom row.
		name, _ := revUnder(t, r, src, band, 5)
		r.shownAt(r.hlAt(src, name), text)
		b, _ := paintBoxAt(r, 2, "HV")
		if !b.ok {
			t.Fatal("premise: expected shortened box")
		}
		if len(b.lines) != 3 || !strings.Contains(b.lines[2], "HVSIG") {
			t.Fatalf("premise: painted lines %q, want 3-line signature", b.lines)
		}
		if got := r.hlBoxLines(b); got != 3 {
			t.Fatalf("shortened box is %d rows tall for 3 lines of text (trailing blank row painted): box=%v lines=%q", got, b.box, b.lines)
		}
	})
}
