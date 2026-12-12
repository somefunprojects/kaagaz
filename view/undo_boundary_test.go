package view

import (
	"strings"
	"testing"
)

// R84: SeenRange of a line after an agent's edit at one boundary of that
// line. An edit that only moves the line (lines put or cut around it) keeps
// it seen; one that changes its bytes or its break makes SeenRange false.
// CRLF text too.
func TestSeenRangeLineRuleBoundaries(t *testing.T) {
	type edit func(tx string, ls, le int) (start, end int, text string)
	for _, crlf := range []bool{false, true} {
		nl := "\n"
		if crlf {
			nl = "\r\n"
		}
		for _, c := range []struct {
			name  string
			moves bool // only moves the line
			e     edit
		}{
			{"a line put at its start", true, func(_ string, ls, _ int) (int, int, string) { return ls, ls, "agent" + nl }},
			{"a line put after its break", true, func(tx string, _, le int) (int, int, string) {
				p := le + len(nl)
				return p, p, "agent" + nl
			}},
			{"a break and text put at its end", true, func(_ string, _, le int) (int, int, string) { return le, le, nl + "agent" }},
			{"a line put far above", true, func(_ string, ls, _ int) (int, int, string) { return ls - 40*len(nl), ls - 40*len(nl), "agent" + nl }},
			{"the line above cut", true, func(tx string, ls, _ int) (int, int, string) {
				prev := strings.LastIndex(tx[:ls-len(nl)], nl) + len(nl)
				return prev, ls, ""
			}},
			{"text put at its start", false, func(_ string, ls, _ int) (int, int, string) { return ls, ls, "A" }},
			{"text put before its break", false, func(_ string, _, le int) (int, int, string) { return le, le, "A" }},
			{"text put inside", false, func(_ string, ls, _ int) (int, int, string) { return ls + 2, ls + 2, "A" }},
			{"bytes cut at its start", false, func(_ string, ls, _ int) (int, int, string) { return ls, ls + 2, "" }},
			{"its break cut", false, func(_ string, _, le int) (int, int, string) { return le, le + len(nl), "" }},
		} {
			lines := rev3Lines(200)
			if crlf {
				lines = strings.ReplaceAll(lines, "\n", "\r\n")
			}
			doc, ed, sf, frame := rev3View(t, lines, false)
			tx := doc.Buf.Snapshot().Text()
			at := tx.LineEnd(100)
			if crlf {
				at = strings.Index(tx.String(), "line 101\r") + len("line 101")
			}
			ed.SelectRange(sf, at, at)
			sf.Type("XYZ")
			frame()
			frame()
			what := c.name
			if crlf {
				what += " (CRLF)"
			}
			if rowOf(sf.Grid(), "XYZ") < 0 {
				t.Fatalf("%s: setup:\n%s", what, sf.Dump())
			}
			s := doc.Buf.Snapshot().Text().String()
			x := strings.Index(s, "XYZ")
			ls := strings.LastIndex(s[:x], nl) + len(nl)
			le := x + 3
			st, en, text := c.e(s, ls, le)
			if st < 0 || st > len(s) || en > len(s) || text == "" && st == en {
				continue
			}
			rev3Agent(t, doc, st, en, text)
			ed.sync()
			x = strings.Index(ed.Text(), "XYZ")
			seen := ed.SeenRange(x, x+3)
			if seen != c.moves {
				t.Errorf("%s: R84 SeenRange=%v, want %v", what, seen, c.moves)
			}
		}
	}
}
