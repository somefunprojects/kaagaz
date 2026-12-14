package ui

// Reviewer guards for hover cut (6be07c341 over editor).
// Every test in this file PASSES on 6be07c341 and pins Attacks 1-7 and
// mutations not caught by existing tests.

import (
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
)

// Attack 1 (P2 vs P4): exact 398/399/400-byte lines ending in "…" (uncut),
// 401+ byte lines ending in "…" (cut to one mark), "……" straddling 395..400,
// and confirming strings.TrimRight(x, "…") does not eat non-"…" runes sharing
// UTF-8 prefix bytes or split UTF-8.
func TestZZRevHoverCutGuardEllipsisBoundaries(t *testing.T) {
	a := func(n int) string { return strings.Repeat("a", n) }

	// Uncut lines of exact byte lengths 398, 399, 400 ending in "…" (3 bytes): shown as sent (P4).
	for _, n := range []int{395, 396, 397} {
		in := a(n) + "…"
		got := hoverLines(in)
		if len(got) != 1 || got[0] != in || len(got[0]) != n+3 {
			t.Fatalf("len %d ending in ellipsis: got len=%d match=%v", n+3, len(got[0]), got[0] == in)
		}
	}
	// Exact 400 bytes ending in "……" (uncut): both marks preserved (P4).
	in400dd := a(394) + "……"
	if got := hoverLines(in400dd); len(got) != 1 || got[0] != in400dd {
		t.Fatalf("400 bytes ending in double ellipsis: got len=%d suffix=%q", len(got[0]), got[0][len(got[0])-9:])
	}
	// Exact 400 bytes ending in "…" plus trailing spaces/tabs/CR: still uncut (P3+P4).
	for _, trail := range []string{strings.Repeat(" ", 500), strings.Repeat("\t", 500), strings.Repeat(" ", 450) + "\r"} {
		in := a(397) + "…" + trail
		got := hoverLines(in)
		if len(got) != 1 || got[0] != a(397)+"…" {
			t.Fatalf("400-byte ellipsis + trailing blanks (%d bytes): got len=%d", len(trail), len(got[0]))
		}
	}

	// 401+ bytes ending in "…": cut to <= 400 bytes, valid UTF-8, exactly one "…".
	for _, n := range []int{398, 399, 402, 450} {
		in := a(n) + "…"
		got := hoverLines(in)
		if len(got) != 1 || got[0] != a(397)+"…" || len(got[0]) != 400 || !utf8.ValidString(got[0]) {
			t.Fatalf("a(%d)+ellipsis: got len=%d valid=%v suffix=%q", n, len(got[0]), utf8.ValidString(got[0]), got[0][max(0, len(got[0])-9):])
		}
	}

	// Bytes 395..400 are "……" (401 bytes and 404 bytes), and 394..399 are "……" (403 bytes):
	// cut to one "…", <= 400 bytes, valid UTF-8.
	for _, tc := range []struct {
		name, in, want string
	}{
		{"395..400_exact_401", a(395) + "……", a(395) + "…"},
		{"395..400_long_404", a(395) + "……zzz", a(395) + "…"},
		{"394..399_long_403", a(394) + "……zzz", a(394) + "…"},
	} {
		got := hoverLines(tc.in)
		if len(got) != 1 || got[0] != tc.want || len(got[0]) > 400 || !utf8.ValidString(got[0]) || strings.HasSuffix(got[0], "……") {
			t.Fatalf("%s: got len=%d valid=%v suffix=%q", tc.name, len(got[0]), utf8.ValidString(got[0]), got[0][max(0, len(got[0])-9):])
		}
	}

	// strings.TrimRight(x, "…") must NOT eat runes that share UTF-8 bytes with U+2026
	// (0xE2 0x80 0xA6): U+2025 "‥", U+2024 "․", U+2027 "‧", U+2014 "—".
	for _, r := range []string{"‥", "․", "‧", "—"} {
		in := a(394) + r + "zzzzz" // r occupies bytes 394..396 (right at the 397 cut)
		got := hoverLines(in)
		want := a(394) + r + "…"
		if len(got) != 1 || got[0] != want || len(got[0]) != 400 || !utf8.ValidString(got[0]) {
			t.Fatalf("neighbor rune %q: got len=%d valid=%v suffix=%q, want suffix=%q",
				r, len(got[0]), utf8.ValidString(got[0]), got[0][max(0, len(got[0])-9):], want[len(want)-9:])
		}
	}
}

// Attack 2 (6th line) + Attack 7 mutation guard (line 385 must enforce the 400-byte cap
// even when line 6 was 398-400 bytes and did not end in "…").
func TestZZRevHoverCutGuardSixthLine(t *testing.T) {
	a := func(n int) string { return strings.Repeat("a", n) }

	// 6th line's own text ends in "…" (short, 398, 399, 400 bytes) + 7th follows:
	// must end in one "…", not two, and lose NO text.
	for _, line6 := range []string{"foo…", a(395) + "…", a(396) + "…", a(397) + "…"} {
		got := hoverLines("1\n2\n3\n4\n5\n" + line6 + "\n7")
		if len(got) != 6 || got[5] != line6 || strings.HasSuffix(got[5], "……") || len(got[5]) > 400 {
			t.Fatalf("6th=%d bytes ending in ellipsis: got len=%d match=%v", len(line6), len(got[5]), got[5] == line6)
		}
	}

	// 6th line is exactly "…" or "……" + 7th follows -> single "…".
	for _, line6 := range []string{"…", "……", "………"} {
		got := hoverLines("1\n2\n3\n4\n5\n" + line6 + "\n7")
		if len(got) != 6 || got[5] != "…" {
			t.Fatalf("6th=%q + 7th: got %q, want \"…\"", line6, got[5])
		}
	}

	// 6th line is exactly 398, 399, or 400 bytes NOT ending in "…" + 7th follows:
	// mark must fit inside 400 bytes (catches mutating line 385 to TrimRight+"…" without cutAt).
	for _, tc := range []struct {
		name, line6, want string
	}{
		{"398_ascii", a(398), a(397) + "…"},
		{"399_ascii", a(399), a(397) + "…"},
		{"400_ascii", a(400), a(397) + "…"},
		{"400_emoji_at_end", a(396) + "😀", a(396) + "…"},
		{"398_euro_at_end", a(395) + "€", a(395) + "…"},
		{"400_double_ellipsis", a(394) + "……", a(394) + "…"},
	} {
		got := hoverLines("1\n2\n3\n4\n5\n" + tc.line6 + "\n7")
		if len(got) != 6 || got[5] != tc.want || len(got[5]) > 400 || !utf8.ValidString(got[5]) {
			t.Fatalf("%s: got len=%d valid=%v suffix=%q, want len=%d",
				tc.name, len(got[5]), utf8.ValidString(got[5]), got[5][max(0, len(got[5])-9):], len(tc.want))
		}
	}

	// Blank rows counted in the 6, and trailing long-blank/fence 7th lines do not mark line 6.
	for _, tc := range []struct {
		name, in string
		want     []string
	}{
		{"5_text_3_blanks_then_text", "1\n2\n3\n4\n5\n\n\n\n7", []string{"1", "2", "3", "4", "5", "…"}},
		{"5_text_3_blanks_no_text", "1\n2\n3\n4\n5\n\n\n\n", []string{"1", "2", "3", "4", "5"}},
		{"5_text_3_blanks_then_fence", "1\n2\n3\n4\n5\n\n\n\n```go\n", []string{"1", "2", "3", "4", "5"}},
		{"4_text_blank_6th_text_7th_text", "1\n2\n3\n4\n\n6\n7", []string{"1", "2", "3", "4", "", "6…"}},
		{"6_text_then_500_spaces_blank", "1\n2\n3\n4\n5\n6\n" + strings.Repeat(" ", 500), []string{"1", "2", "3", "4", "5", "6"}},
		{"6_text_then_500_tabs_blank", "1\n2\n3\n4\n5\n6\n" + strings.Repeat("\t", 500), []string{"1", "2", "3", "4", "5", "6"}},
		{"6_text_then_fence_only", "1\n2\n3\n4\n5\n6\n```", []string{"1", "2", "3", "4", "5", "6"}},
	} {
		got := hoverLines(tc.in)
		if strings.Join(got, "|") != strings.Join(tc.want, "|") || len(got) != len(tc.want) {
			t.Fatalf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Attack 3 (P3) + Attack 7 mutation guard (line 368 TrimLeft(tail, " \t\r") must NOT
// be broadened to strings.TrimSpace(tail), which would treat NBSP/Unicode space/FF/VT as blank).
func TestZZRevHoverCutGuardBlanksAndUnicodeSpaces(t *testing.T) {
	sp := func(n int) string { return strings.Repeat(" ", n) }
	tb := func(n int) string { return strings.Repeat("\t", n) }

	// Tail of blanks then a lone "\r": not marked; blank-only line with trailing "\r": blank.
	if got := hoverLines("func F()" + sp(410) + "\r"); len(got) != 1 || got[0] != "func F()" {
		t.Fatalf("tail blanks + CR: got %q", got)
	}
	if got := hoverLines(sp(410) + "\r"); len(got) != 0 {
		t.Fatalf("blank line + CR: got %q, want nil", got)
	}

	// Non-ASCII spaces and control whitespace (NBSP, em-space, ideographic space, FF, VT)
	// past byte 401 ARE text by P3 and must cause a cut mark (catches TrimSpace mutation).
	for _, tc := range []struct {
		name, ch string
	}{
		{"nbsp", "\u00a0"},
		{"em_space", "\u2003"},
		{"ideographic_space", "\u3000"},
		{"form_feed", "\f"},
		{"vertical_tab", "\v"},
	} {
		if got := hoverLines("a" + sp(405) + tc.ch); len(got) != 1 || got[0] != "a…" {
			t.Fatalf("a + 405 spaces + %s: got %q, want [\"a…\"]", tc.name, got)
		}
		if got := hoverLines(sp(405) + tc.ch); len(got) != 1 || got[0] != "…" {
			t.Fatalf("405 spaces + %s: got %q, want [\"…\"]", tc.name, got)
		}
	}

	// Exact 64 KiB boundary for blanks (tail <= 64<<10 is blank, tail == 64<<10+1 counts as text).
	if got := hoverLines(sp(64 << 10)); len(got) != 0 {
		t.Fatalf("64 KiB spaces: got %q, want nil", got)
	}
	if got := hoverLines(sp(401 + 64<<10)); len(got) != 0 {
		t.Fatalf("401 + 64 KiB spaces (tail==64KiB): got %q, want nil", got)
	}
	if got := hoverLines(sp(402 + 64<<10)); len(got) != 1 || got[0] != "…" {
		t.Fatalf("402 + 64 KiB spaces (tail==64KiB+1): got %q, want [\"…\"]", got)
	}
	if got := hoverLines("a" + sp(64<<10)); len(got) != 1 || got[0] != "a" {
		t.Fatalf("a + 64 KiB spaces: got %q, want [\"a\"]", got)
	}
	if got := hoverLines("a" + sp(400+64<<10)); len(got) != 1 || got[0] != "a" {
		t.Fatalf("a + 400 + 64 KiB spaces: got %q, want [\"a\"]", got)
	}
	if got := hoverLines("a" + sp(401+64<<10)); len(got) != 1 || got[0] != "a…" {
		t.Fatalf("a + 401 + 64 KiB spaces: got %q, want [\"a…\"]", got)
	}

	// First 401 bytes all tabs (expands to 1604 spaces): trimmed to blank, not "…" or 400 spaces.
	for _, n := range []int{401, 500, 64 << 10} {
		if got := hoverLines(tb(n)); len(got) != 0 {
			t.Fatalf("%d tabs: got %d rows (len0=%d), want nil", n, len(got), len(got[0]))
		}
		if got := hoverLines("a\n" + tb(n) + "\nb"); strings.Join(got, "|") != "a||b" {
			t.Fatalf("a + %d tabs + b: got %q, want [a \"\" b]", n, got)
		}
	}
}

// Attack 4 (Tabs + multi-byte rune straddling 397 after expansion).
func TestZZRevHoverCutGuardTabsAndMultiByte(t *testing.T) {
	sp := func(n int) string { return strings.Repeat(" ", n) }
	tb := func(n int) string { return strings.Repeat("\t", n) }

	for _, tc := range []struct {
		name, in, want string
	}{
		{"100_tabs_then_x", tb(100) + "x", sp(397) + "…"},
		{"99_tabs_4byte_exact_400", tb(99) + "😀", sp(396) + "😀"},
		{"99_tabs_4byte_trailing_spaces", tb(99) + "😀" + sp(50), sp(396) + "😀"},
		{"99_tabs_4byte_straddling_397", tb(99) + "😀z", sp(396) + "…"},
		{"98_tabs_euro_straddling_397", tb(98) + "aaa€zzz", sp(392) + "aaa…"},
		{"98_tabs_ellipsis_straddling_397", tb(98) + "aaa…zzz", sp(392) + "aaa…"},
		{"98_tabs_ellipsis_ending_at_397", tb(98) + "aa…zzzz", sp(392) + "aa…"},
		{"99_tabs_a_then_4byte_at_397", tb(99) + "a😀", sp(396) + "a…"},
	} {
		got := hoverLines(tc.in)
		if len(got) != 1 || got[0] != tc.want || len(got[0]) > 400 || !utf8.ValidString(got[0]) || strings.HasSuffix(got[0], "……") {
			t.Fatalf("%s: got len=%d valid=%v suffix=%q, want len=%d",
				tc.name, len(got[0]), utf8.ValidString(got[0]), got[0][max(0, len(got[0])-9):], len(tc.want))
		}
	}
}

// Attack 5 (Real path: hoverAnswered -> paintHover -> labelIn).
// Checks painted glyph runs for Attacks 1-4 on a wide pane (labelIn must not
// strip or double a mark) and verifies CRLF input matches LF input identically.
func TestZZRevHoverCutGuardRealPathPaint(t *testing.T) {
	a := func(n int) string { return strings.Repeat("a", n) }
	sp := func(n int) string { return strings.Repeat(" ", n) }
	tb := func(n int) string { return strings.Repeat("\t", n) }

	paintWide := func(t *testing.T, text string) (string, []string) {
		t.Helper()
		r := newHovRig(t, hpFiles())
		r.size = port.Point{X: 7000, Y: 400}
		r.hframe()
		r.shownAt(r.on("Helper()", 1), text)
		b, _ := paintBoxAt(r, 2, "HV")
		if !b.ok {
			t.Fatalf("box not painted for len=%d", len(text))
		}
		return r.w.hov.text, b.lines
	}

	for _, tc := range []struct {
		name, in string
		want     []string
	}{
		{
			"400_byte_uncut_own_ellipsis",
			"HV" + a(395) + "…",
			[]string{"HV" + a(395) + "…"},
		},
		{
			"405_byte_own_ellipsis_at_394_one_mark",
			"HV" + a(392) + "…yyyyy",
			[]string{"HV" + a(392) + "…"},
		},
		{
			"sixth_400_bytes_plus_seventh",
			"HV1\n2\n3\n4\n5\n" + a(400) + "\n7",
			[]string{"HV1", "2", "3", "4", "5", a(397) + "…"},
		},
		{
			"sixth_ends_in_ellipsis_plus_seventh",
			"HV1\n2\n3\n4\n5\n" + a(397) + "…\n7",
			[]string{"HV1", "2", "3", "4", "5", a(397) + "…"},
		},
		{
			"trailing_500_spaces_and_tabs_no_mark",
			"HV1" + sp(500) + "\n" + tb(500) + "\nHV2" + tb(500),
			[]string{"HV1", "HV2"},
		},
		{
			"nbsp_past_401_spaces_marked",
			"HV" + sp(405) + "\u00a0",
			[]string{"HV…"},
		},
		{
			"tabs_expanding_past_400_with_emoji_straddle",
			"HV" + tb(98) + "aa😀z",
			[]string{"HV" + sp(392) + "aa…"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, lines := paintWide(t, tc.in)
			if strings.Join(lines, "|") != strings.Join(tc.want, "|") || len(lines) != len(tc.want) {
				t.Fatalf("painted %d lines, want %d:\n got %q\nwant %q", len(lines), len(tc.want), hcShortAll(lines), hcShortAll(tc.want))
			}
			for i, ln := range lines {
				if len(ln) > 400 || !utf8.ValidString(ln) {
					t.Fatalf("painted line %d invalid: len=%d valid=%v", i, len(ln), utf8.ValidString(ln))
				}
			}
		})
	}

	t.Run("crlf_matches_lf_through_hoverAnswered_and_paint", func(t *testing.T) {
		lf := "```go\nfunc Helper() HVSIG" + sp(450) + "\n```\n\n" +
			"HVdoc1" + tb(450) + "\n" +
			tb(500) + "\n" +
			"HVdoc2\n" +
			a(400) + "\n" +
			"7th line"
		crlf := strings.ReplaceAll(lf, "\n", "\r\n")
		storedLF, linesLF := paintWide(t, lf)
		storedCRLF, linesCRLF := paintWide(t, crlf)
		if storedLF != storedCRLF {
			t.Fatalf("hov.text differs:\n  LF=%q\nCRLF=%q", hcShort(storedLF), hcShort(storedCRLF))
		}
		if strings.Join(linesLF, "|") != strings.Join(linesCRLF, "|") {
			t.Fatalf("painted lines differ:\n  LF=%q\nCRLF=%q", hcShortAll(linesLF), hcShortAll(linesCRLF))
		}
	})
}

// Attack 6 (P6): bounded work and allocations on 10 MB lines, 100,000 short
// lines, and a 64 KiB line of tabs. Logs exact numbers and asserts no allocation
// scales with a 10 MB line.
func TestZZRevHoverCutGuardBoundedWork(t *testing.T) {
	cases := []struct {
		name   string
		in     string
		wantN  int
		want0  string
		maxB   uint64 // max allocated bytes per call
		maxAll float64
	}{
		{"10MB_spaces", strings.Repeat(" ", 10<<20), 1, "…", 8 << 10, 10},
		{"10MB_text", strings.Repeat("x", 10<<20), 1, strings.Repeat("x", 397) + "…", 8 << 10, 10},
		{"100k_short_lines", strings.Repeat("short line\n", 100_000), 6, "short line", 8 << 10, 15},
		{"64KiB_tabs", strings.Repeat("\t", 64<<10), 0, "", 8 << 10, 10},
	}

	for _, tc := range cases {
		// Correctness check first.
		got := hoverLines(tc.in)
		if len(got) != tc.wantN || (tc.wantN > 0 && got[0] != tc.want0) {
			t.Fatalf("%s: got %d lines (first=%q), want %d", tc.name, len(got), hcShort(strings.Join(got, "|")), tc.wantN)
		}

		// Measure time (average of 50 calls), alloc count, and bytes/op.
		const runs = 50
		t0 := time.Now()
		for range runs {
			_ = hoverLines(tc.in)
		}
		perCall := time.Since(t0) / runs

		allocs := testing.AllocsPerRun(20, func() {
			_ = hoverLines(tc.in)
		})

		runtime.GC()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		for range runs {
			_ = hoverLines(tc.in)
		}
		runtime.ReadMemStats(&m1)
		bytesPerOp := (m1.TotalAlloc - m0.TotalAlloc) / runs

		t.Logf("P6 %-18s: %v/op, %.1f allocs/op, %d B/op", tc.name, perCall, allocs, bytesPerOp)
		if allocs > tc.maxAll {
			t.Fatalf("%s: %.1f allocs/op > %.1f", tc.name, allocs, tc.maxAll)
		}
		if bytesPerOp > tc.maxB {
			t.Fatalf("%s: %d B/op > %d", tc.name, bytesPerOp, tc.maxB)
		}
	}
}
