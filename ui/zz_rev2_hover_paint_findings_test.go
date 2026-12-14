package ui

// Round-2 reviewer findings for hover paint (6306859ba over 0b1f26ef2).
// Every test in this file fails on the branch and names the broken promise.

import (
	"strings"
	"testing"
)

// FINDING 1 (SMALL, own to round 2 — hoverLines pre-slice before TrimRight).
// Promise broken: plain lines with no blank lines at either end and a cut mark
// only on lines that actually exceed the cap.
//
// In round 2, hoverLines sets p := ln[:cutAt(ln, 401)] and long := len(p) < len(ln)
// BEFORE expanding tabs and trimming trailing spaces, then cuts whenever
// long || len(p) > 400. A blank line of >= 402 spaces or tabs trims to "" yet
// still has long == true, so hoverCut("") turns a blank line into a visible "…"
// row; and a short line padded with >= 402 bytes of trailing spaces gets a
// spurious "…".
func TestZZRev2HoverLinesLongTrailingWhitespace(t *testing.T) {
	t.Run("blank_line_of_402_spaces_becomes_ellipsis", func(t *testing.T) {
		if got := hoverLines(strings.Repeat(" ", 402)); len(got) != 0 {
			t.Fatalf("hoverLines(402 spaces) = %q, want nil", got)
		}
		if got := hoverLines(strings.Repeat("\t", 402)); len(got) != 0 {
			t.Fatalf("hoverLines(402 tabs) = %q, want nil", got)
		}
	})

	t.Run("painted_trailing_402_space_blank_line_adds_stray_row", func(t *testing.T) {
		// End-to-end through hoverAnswered + paintHover: a trailing blank line
		// of 402 spaces after real text paints a stray second row "…".
		r := newHovRig(t, hpFiles())
		r.shownAt(r.on("Helper()", 1), "func Helper() HVSIG\n"+strings.Repeat(" ", 402))
		b := r.paint()
		if !b.ok || len(b.lines) != 1 || b.lines[0] != "func Helper() HVSIG" {
			t.Fatalf("trailing 402-space blank line painted %q (ok=%v), want 1 line", b.lines, b.ok)
		}
	})

	t.Run("short_line_with_400_trailing_spaces_gets_spurious_ellipsis", func(t *testing.T) {
		got := hoverLines("func F()" + strings.Repeat(" ", 400))
		if len(got) != 1 || got[0] != "func F()" {
			t.Fatalf("hoverLines(short + 400 spaces) = %q, want [\"func F()\"]", got)
		}
	})
}

// FINDING 2 (SMALL, own to round 2 — hoverCut / hoverLines double ellipsis).
// Promise broken: "a cut line ends in exactly one ellipsis that the painter
// never strips".
//
// hoverCut returns s[:cutAt(s, 400-len("…"))] + "…" without trimming trailing
// "…" after cutAt, and hoverLines's 7th-line branch only trims a single "…"
// before calling hoverCut. A >400-byte line whose byte 394..396 is "…", a
// 398-byte 6th line with "…" at byte 394..396 followed by a 7th line, or a
// 6th line already ending in "……" followed by a 7th line all emit "……".
func TestZZRev2HoverLinesDoubleEllipsis(t *testing.T) {
	t.Run("over_400_byte_line_with_ellipsis_at_394", func(t *testing.T) {
		ln := strings.Repeat("x", 394) + "…" + "yyyyy" // 402 bytes; single "…" at bytes 394..396
		got := hoverLines(ln)
		if len(got) != 1 {
			t.Fatalf("len=%d", len(got))
		}
		if strings.HasSuffix(got[0], "……") {
			t.Fatalf("cut >400-byte line ended with double ellipsis: %q", got[0][len(got[0])-12:])
		}
	})

	t.Run("sixth_line_398_bytes_with_ellipsis_at_394_and_seventh_line", func(t *testing.T) {
		line6 := strings.Repeat("x", 394) + "…" + "y" // 398 bytes
		got := hoverLines("1\n2\n3\n4\n5\n" + line6 + "\n7")
		if len(got) != 6 {
			t.Fatalf("len=%d", len(got))
		}
		if strings.HasSuffix(got[5], "……") {
			t.Fatalf("cut 6th line ended with double ellipsis: %q", got[5][len(got[5])-12:])
		}
	})

	t.Run("sixth_line_ending_in_double_ellipsis_and_seventh_line", func(t *testing.T) {
		got := hoverLines("1\n2\n3\n4\n5\nfoo……\n7")
		if len(got) != 6 {
			t.Fatalf("len=%d", len(got))
		}
		if strings.HasSuffix(got[5], "……") {
			t.Fatalf("cut 6th line ended with double ellipsis: %q", got[5])
		}
	})
}
