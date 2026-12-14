package ui

// hoverLines and hoverCut: a line is marked "…" only when text (not blanks)
// was lost, a marked line ends in exactly one "…" that fits labelIn's 400-byte
// cap, and the mark stays whenever more follows, even after a full stop
// (front, 2026-12-14).

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func hcWant(t *testing.T, in string, want ...string) {
	t.Helper()
	got := hoverLines(in)
	if strings.Join(got, "\n") != strings.Join(want, "\n") || len(got) != len(want) {
		t.Fatalf("hoverLines(%q)\n got %q\nwant %q", hcShort(in), hcShortAll(got), hcShortAll(want))
	}
	hcShape(t, in, got)
}

// hcShape checks what every shaped answer must be.
func hcShape(t *testing.T, in string, got []string) {
	t.Helper()
	if len(got) > hoverMax {
		t.Fatalf("%q: %d lines > %d", hcShort(in), len(got), hoverMax)
	}
	for i, ln := range got {
		switch {
		case len(ln) > 400:
			t.Fatalf("%q: line %d is %d bytes > 400", hcShort(in), i, len(ln))
		case utf8.ValidString(in) && !utf8.ValidString(ln):
			t.Fatalf("%q: line %d not valid UTF-8: %q", hcShort(in), i, hcShort(ln))
		case strings.HasSuffix(ln, "……") && !strings.Contains(in, "……"):
			t.Fatalf("%q: line %d ends in two marks: %q", hcShort(in), i, hcShort(ln))
		case strings.ContainsAny(ln, "\t\r\n"):
			t.Fatalf("%q: line %d holds a tab, CR or newline: %q", hcShort(in), i, hcShort(ln))
		case (i == 0 || i == len(got)-1) && ln == "":
			t.Fatalf("%q: blank line at an end: %q", hcShort(in), hcShortAll(got))
		}
	}
}

func hcShort(s string) string {
	if len(s) <= 60 {
		return s
	}
	i := len(s) - 20
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return fmt.Sprintf("%s…[%d bytes]…%s", s[:cutAt(s, 30)], len(s), s[i:])
}

func hcShortAll(ss []string) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = hcShort(s)
	}
	return out
}

func TestHoverCutTrailingBlanks(t *testing.T) {
	sp, tb := func(n int) string { return strings.Repeat(" ", n) }, func(n int) string { return strings.Repeat("\t", n) }
	for _, n := range []int{1, 399, 400, 401, 402, 1000} {
		hcWant(t, "func F()"+sp(n), "func F()")
		hcWant(t, "func F()"+tb(n), "func F()")
		hcWant(t, "func F()"+sp(n)+"\r", "func F()")
		hcWant(t, "func F()"+sp(n)+"\nDoc.", "func F()", "Doc.")
		hcWant(t, sp(n))
		hcWant(t, tb(n))
	}
	// A blank line of 500 tabs (2000 spaces once expanded) between two text
	// lines is a blank row, not "…".
	hcWant(t, "a\n"+tb(500)+"\nb", "a", "", "b")
	hcWant(t, "a\n"+sp(500)+"\r\nb", "a", "", "b")
	// Text after a long run of blanks on the same line is lost: marked.
	hcWant(t, "a"+sp(500)+"more", "a…")
	hcWant(t, "a"+tb(500)+"more", "a…")
	hcWant(t, sp(500)+"x", "…")
	// Blanks are read on past the 401 bytes only to 64 KiB (the whole answer's
	// cap, goplsclient.HoverCap): more than that counts as text.
	hcWant(t, "a"+sp(400+64<<10), "a")
	hcWant(t, "a"+sp(401+64<<10), "a…")
}

func TestHoverCutOwnEllipsis(t *testing.T) {
	x := func(n int) string { return strings.Repeat("x", n) }
	// gopls's own "…" at bytes 394..396, the cut at 397: one mark.
	hcWant(t, x(394)+"…"+"yyyy more text", x(394)+"…")
	hcWant(t, x(391)+"……"+"yyyy more text", x(391)+"…")
	hcWant(t, x(394)+"…\n2\n3\n4\n5\n6", x(394)+"…", "2", "3", "4", "5", "6")
	// A line that is exactly "…", or holds "……" not at a cut: as sent.
	hcWant(t, "…", "…")
	hcWant(t, "a……b\nend……", "a……b", "end……")
	hcWant(t, x(390)+"……", x(390)+"……")
	// The 6th line already cut, a 7th follows: one mark.
	hcWant(t, "1\n2\n3\n4\n5\n"+x(450)+"\n7", "1", "2", "3", "4", "5", x(397)+"…")
	hcWant(t, "1\n2\n3\n4\n5\n"+x(394)+"…yyyyyyy\n7", "1", "2", "3", "4", "5", x(394)+"…")
	hcWant(t, "1\n2\n3\n4\n5\nfoo……\n7", "1", "2", "3", "4", "5", "foo…")
	hcWant(t, "1\n2\n3\n4\n5\n…\n7", "1", "2", "3", "4", "5", "…")
	// The 6th line's own "…", nothing after: as sent.
	hcWant(t, "1\n2\n3\n4\n5\nfoo……", "1", "2", "3", "4", "5", "foo……")
}

func TestHoverCutSentenceEnd(t *testing.T) {
	x := func(n int) string { return strings.Repeat("x", n) }
	// The 6th line ends a sentence and a 7th has text: the mark stays.
	hcWant(t, "1\n2\n3\n4\n5\nEnd.\n7", "1", "2", "3", "4", "5", "End.…")
	hcWant(t, "1\n2\n3\n4\n5\nEnd.\n\n\n7", "1", "2", "3", "4", "5", "End.…")
	// The last line ends a sentence and nothing, or only blanks, follow: none.
	hcWant(t, "func F()\nEnd.", "func F()", "End.")
	hcWant(t, "func F()\nEnd.\n\n   \n\t\t\n", "func F()", "End.")
	hcWant(t, "1\n2\n3\n4\n5\nEnd.\n\n \n", "1", "2", "3", "4", "5", "End.")
	hcWant(t, "End."+strings.Repeat(" ", 600), "End.")
	// One line cut exactly after a full stop with more text after: the mark stays.
	hcWant(t, x(396)+". More text.", x(396)+".…")
	hcWant(t, x(396)+"."+strings.Repeat(" ", 10)+"More", x(396)+".…")
}

func TestHoverCutRunesAndTabs(t *testing.T) {
	a := func(n int) string { return strings.Repeat("a", n) }
	// A 3-byte rune at bytes 395..397 straddles the cut at 397.
	hcWant(t, a(395)+"€"+a(10), a(395)+"…")
	// A 3-byte rune ending at byte 397, the cut right after it.
	hcWant(t, a(394)+"€"+a(10), a(394)+"€…")
	// A 4-byte rune at bytes 398..401 straddles the 401-byte read.
	hcWant(t, a(398)+"😀z", a(397)+"…")
	hcWant(t, a(396)+"😀", a(396)+"😀")
	hcWant(t, a(397)+"😀", a(397)+"…")
	// A 2-byte rune at bytes 399..400 straddles the read too: 401 bytes cut.
	hcWant(t, a(399)+"é", a(397)+"…")
	hcWant(t, a(398)+"é", a(398)+"é")
	// A CR before the newline at the cut.
	hcWant(t, a(400)+"\r\nb", a(400), "b")
	hcWant(t, a(401)+"\r\nb", a(397)+"…", "b")
	hcWant(t, a(400)+"\r"+strings.Repeat(" ", 300)+"\r\nb", a(400), "b")
	// Tabs expand to four spaces after the read: the cut holds after it.
	hcWant(t, strings.Repeat("\t", 99)+"xy", strings.Repeat(" ", 396)+"xy")
	hcWant(t, strings.Repeat("\t", 99)+"xyzzy", strings.Repeat(" ", 396)+"x…")
	hcWant(t, strings.Repeat("\t", 200)+"x", strings.Repeat(" ", 397)+"…")
	hcWant(t, strings.Repeat("x\t", 150), strings.Repeat("x    ", 79)+"x …")
}

// hcGen makes inputs from pieces gopls-like and hostile, by a fixed LCG: the
// same inputs every run.
func hcGen(n int) []string {
	pieces := []string{"a", "word ", "€", "😀", "é", " ", "\t", ".", "…", "……", "```", "\r\n", "\n", "\n\n"}
	var out []string
	s := uint64(0x9e3779b97f4a7c15)
	next := func(k int) int {
		s = s*6364136223846793005 + 1442695040888963407
		return int((s >> 33) % uint64(k))
	}
	for range n {
		var b strings.Builder
		for range 1 + next(12) {
			p := pieces[next(len(pieces))]
			reps := 1
			switch next(4) {
			case 0:
				reps = 1 + next(600)
			case 1:
				reps = 1 + next(40)
			}
			if strings.Contains(p, "\n") {
				reps = min(reps, 3)
			}
			b.WriteString(strings.Repeat(p, reps))
		}
		out = append(out, b.String())
	}
	return out
}

// hcModel is what hoverLines must show, built the slow way from whole lines:
// each row with its source line's full shown text (CR dropped, tabs as four
// spaces, trailing spaces trimmed), at most hoverMax, and whether rows were
// dropped after the last.
type hcRow struct {
	full  string // the source line as shown uncut; "" for a blank row
	blank bool
}

func hcModel(in string) (rows []hcRow, more bool) {
	pend := 0
	for ln := range strings.SplitSeq(in, "\n") {
		full := strings.TrimRight(strings.ReplaceAll(strings.TrimSuffix(ln, "\r"), "\t", "    "), " ")
		switch {
		case strings.HasPrefix(strings.TrimSpace(full), "```"):
		case full == "":
			pend += min(len(rows), 1)
		default:
			for ; pend > 0; pend-- {
				rows = append(rows, hcRow{blank: true})
			}
			rows = append(rows, hcRow{full: full})
		}
	}
	if len(rows) > hoverMax {
		return rows[:hoverMax], true
	}
	return rows, false
}

// hcDeepFence: a line whose fence follows more than 396 bytes of blanks once
// tabs are expanded. hoverLines tells a fence from the cut line, so such a line
// is a row (a known limit; gopls sends none), and the model cannot say.
func hcDeepFence(in string) bool {
	for ln := range strings.SplitSeq(in, "\n") {
		i := strings.Index(ln, "```")
		if i >= 0 && strings.TrimLeft(ln[:i], " \t") == "" && len(strings.ReplaceAll(ln[:i], "\t", "    ")) > 396 {
			return true
		}
	}
	return false
}

func TestHoverCutInvariants(t *testing.T) {
	ins := hcGen(3000)
	marked, deep := 0, 0
	for _, in := range ins {
		got := hoverLines(in)
		hcShape(t, in, got)
		if strings.ContainsRune(in, '\r') && strings.Count(in, "\r") != strings.Count(in, "\r\n") {
			continue // no lone CR from the generator; guard anyway
		}
		if hcDeepFence(in) {
			deep++
			continue
		}
		rows, more := hcModel(in)
		if len(got) != len(rows) {
			t.Fatalf("%q: %d rows, model %d: %q", hcShort(in), len(got), len(rows), hcShortAll(got))
		}
		for i, r := range rows {
			cut := len(r.full) > 400 || (more && i == hoverMax-1)
			switch {
			case !cut && got[i] != r.full:
				t.Fatalf("%q: row %d uncut but changed: %q, want %q", hcShort(in), i, hcShort(got[i]), hcShort(r.full))
			case cut && !strings.HasSuffix(got[i], "…"):
				t.Fatalf("%q: row %d lost text but has no mark: %q", hcShort(in), i, hcShort(got[i]))
			case cut && strings.HasSuffix(got[i], "……"):
				t.Fatalf("%q: row %d marked twice: %q", hcShort(in), i, hcShort(got[i]))
			case cut && !strings.HasPrefix(r.full, strings.TrimSuffix(got[i], "…")):
				t.Fatalf("%q: row %d shows %q, not a prefix of its line", hcShort(in), i, hcShort(got[i]))
			}
			if cut {
				marked++
			}
		}
	}
	t.Logf("%d inputs, %d marked rows, %d skipped for a deep fence", len(ins), marked, deep)
	if deep > len(ins)/10 {
		t.Fatalf("premise: %d of %d inputs skipped for a deep fence", deep, len(ins))
	}
	if marked < 100 {
		t.Fatalf("premise: only %d marked rows in %d inputs", marked, len(ins))
	}
}
