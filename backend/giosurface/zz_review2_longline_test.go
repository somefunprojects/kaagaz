package giosurface

// Review 2: the piece-wise layout of a long line against the whole-line
// layout, with the real shaper. A line longer than 4,096 bytes is laid out
// as the rope's chunks (256..512 bytes, cut at any rune boundary); a
// shorter one as segments cut at word starts. The same text is put in a
// short line and at the start of a long one and the caret x of every
// sampled caret stop is compared.

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rivo/uniseg"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

func z2CaretXs(t *testing.T, text string, cols []int) []float32 {
	t.Helper()
	o, ed := newOff(t, text)
	o.Frame(time.Now())
	out := make([]float32, len(cols))
	for i, c := range cols {
		r := utf8.RuneCountInString(text[:c])
		ed.SetSelection(r, r)
		g, _ := ed.CaretGeom()
		out[i] = g.X
	}
	return out
}

// z2Cut is the grapheme boundary of s at or before n.
func z2Cut(s string, n int) int {
	at := 0
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		if _, b := g.Positions(); b <= n {
			at = b
		} else {
			break
		}
	}
	return at
}

func z2Stops(s string, limit int) []int {
	var out []int
	g := uniseg.NewGraphemes(s[:limit])
	for g.Next() {
		a, _ := g.Positions()
		out = append(out, a)
	}
	return out
}

func z2Compare(t *testing.T, unit string) (bad, total int, worst float32, firstBad int) {
	t.Helper()
	// not periodic: the pieces of a periodic line repeat and seams fall on
	// few distinct places
	var sb strings.Builder
	for i := 0; sb.Len() < 12000; i++ {
		sb.WriteString(unit[:z2Cut(unit, i*7%len(unit))])
		sb.WriteString(unit)
	}
	long := sb.String()
	short := long[:z2Cut(long, 3900)]
	stops := z2Stops(short, len(short))
	a := z2CaretXs(t, short+"\n", stops)
	b := z2CaretXs(t, long+"\n", stops)
	firstBad = -1
	for i := range stops {
		d := a[i] - b[i]
		if d < 0 {
			d = -d
		}
		if d > 0.75 {
			if bad++; firstBad < 0 {
				firstBad = stops[i]
			}
		}
		worst = max(worst, d)
	}
	return bad, len(stops), worst, firstBad
}

// Expected: the caret x of a column does not depend on whether the line is
// longer than 4,096 bytes. Tabs, bidi and ligatures are declared degraded
// in DECISIONS item 9 and are only logged; the others are not declared.
func TestZZReview2LongLineCaretXAgainstWholeLine(t *testing.T) {
	cases := []struct {
		name, unit string
		declared   bool
	}{
		{"plain ASCII", "lorem ipsum dolor sit amet 0123456789 ", false},
		{"ASCII with control characters (a log line with colour escapes)", "\x1b[31mERROR\x1b[0m request 42 done ", false},
		{"ASCII with DEL and NUL", "field\x00value\x7f next ", false},
		{"combining marks (NFD)", "café résumé naïve ", false},
		{"Devanagari", "नमस्ते दुनिया कैसे हो ", false},
		{"emoji ZWJ sequences", "ok 👨‍👩‍👧‍👦 fine 🏳️‍🌈 yes ", false},
		{"CJK without spaces", "日本語のテキストは空白を含まない。", false},
		{"tabs", "name\tvalue\tx\tlonger field\t", true},
		{"Arabic", "مرحبا بالعالم هذا نص ", true},
	}
	for _, c := range cases {
		bad, total, worst, first := z2Compare(t, c.unit)
		msg := fmt.Sprintf("%s: %d of %d caret stops in the first 3.9 KB are drawn elsewhere on a long line (worst %.1f px, first at column %d)", c.name, bad, total, worst, first)
		switch {
		case bad == 0:
			t.Logf("%s: identical (%d stops)", c.name, total)
		case c.declared:
			t.Logf("declared degradation: %s", msg)
		default:
			t.Error(msg)
		}
	}
}

// Cost of opening a long line that is not plain ASCII: every piece is
// shaped once to learn its width (lines.go pieceWidth), in the first frame,
// and again whenever the layout is dropped (an undo of two steps, two
// cursors in the line, a scale change).
//
//	Z2_PERF=1 go test ./backend/giosurface -run ZZReview2LongLineFirstFrame -v
func TestZZReview2LongLineFirstFrame(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("wall-clock bound; runs in scripts/check full")
	}
	sizes := []int{1 << 20}
	if os.Getenv("Z2_PERF") != "" {
		sizes = append(sizes, 5<<20)
	}
	for _, unit := range []string{"lorem ipsum dolor sit amet 0123456789 ", "日本語のテキストは空白を含まない。", "naïve café résumé "} {
		for _, size := range sizes {
			var sb strings.Builder
			for i := 0; sb.Len() < size; i++ { // every piece distinct, as in real text
				fmt.Fprintf(&sb, "%s%d ", unit, i)
			}
			text := sb.String()
			o, ed := newOff(t, text)
			t0 := time.Now()
			o.Frame(time.Now())
			first := time.Since(t0)
			t0 = time.Now()
			o.Frame(time.Now())
			second := time.Since(t0)
			r := utf8.RuneCountInString(text) / 2
			ed.SetSelection(r, r)
			o.Frame(time.Now())
			t0 = time.Now()
			o.Type("x")
			o.Frame(time.Now())
			key := time.Since(t0)
			t.Logf("%q x %d KB: first frame %v, second %v, keystroke+frame %v", unit[:8], size>>10, first, second, key)
			if first > loadbudget.Budget(100*time.Millisecond) { // six dropped frames; it grows with the line
				t.Errorf("%q: the first frame of a %d KB single line takes %v", unit[:8], size>>10, first)
			}
		}
	}
}
