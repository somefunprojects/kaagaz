package view

import (
	"fmt"
	"strings"
	"testing"
)

// R93/R84 (r84-newline): a line put in after the latest frame is never
// seen, whatever its bytes (a copy of a painted line, an empty line), and
// a painted line that is still there, its bytes as painted, stays seen
// however lines move around it. CRLF too.
func TestR84NewLineNeverSeen(t *testing.T) {
	for _, crlf := range []bool{false, true} {
		nl := "\n"
		if crlf {
			nl = "\r\n"
		}
		lines := func(n int) string {
			var b strings.Builder
			for i := 1; i <= n; i++ {
				if i == 5 {
					b.WriteString(nl) // line 5: empty
					continue
				}
				fmt.Fprintf(&b, "line %d%s", i, nl)
			}
			return b.String()
		}
		for _, c := range []struct {
			name    string
			edit    func(tx string, l3, l5 int) (int, int, string) // l3: line 3's start, l5: line 5's start
			newLine int                                            // a line now that was put in (index)
			oldLine int                                            // a line now that was painted (index), -1 none
		}{
			{"a copy put above it", func(_ string, l3, _ int) (int, int, string) { return l3, l3, "line 3" + nl }, 2, 3},
			{"a copy put below it", func(tx string, l3, _ int) (int, int, string) {
				p := l3 + len("line 3"+nl)
				return p, p, "line 3" + nl
			}, 3, 2},
			{"empty lines put at an empty line's start", func(_ string, _, l5 int) (int, int, string) { return l5, l5, nl + nl }, 4, -1},
			{"empty lines put after an empty line", func(_ string, _, l5 int) (int, int, string) {
				p := l5 + len(nl)
				return p, p, nl + nl
			}, 6, -1},
			{"a copy put above it, the painted one cut", func(_ string, l3, _ int) (int, int, string) {
				return l3, l3 + len("line 3"+nl), "line 3" + nl
			}, 2, -1},
		} {
			what := c.name
			if crlf {
				what += " (CRLF)"
			}
			doc, ed, _, frame := rev3View(t, lines(30), false)
			frame()
			s := doc.Buf.Snapshot().Text()
			st, en, text := c.edit(s.String(), s.LineStart(2), s.LineStart(4))
			if c.name == "a copy put above it, the painted one cut" {
				// put above, then the painted line cut: two edits
				rev3Agent(t, doc, st, st, text)
				st, en, text = st+len(text), en+len(text), ""
			}
			rev3Agent(t, doc, st, en, text)
			ed.sync()
			tx := ed.text
			ls := tx.LineStart(c.newLine)
			if ed.SeenAsIs(ls, ls, false) || ed.SeenRange(ls, tx.LineEnd(c.newLine)) && tx.LineEnd(c.newLine) > ls {
				t.Errorf("%s: line %d, put in after the frame, called seen", what, c.newLine+1)
			}
			if c.oldLine >= 0 {
				ol := tx.LineStart(c.oldLine)
				if !ed.SeenAsIs(ol, ol, false) {
					t.Errorf("%s: line %d, painted and unchanged, not seen", what, c.oldLine+1)
				}
			}
		}
	}
}
