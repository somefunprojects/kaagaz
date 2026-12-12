package view

import (
	"fmt"
	"strings"
	"testing"
)

// Reviewer (rev-r84-newline). R84 "edits elsewhere never refuse" and this
// branch's promise "moves around them never refuse": a painted empty line,
// still there with its own line break, is seen after an agent edits only
// the line beside it. lineExisted refuses an empty line whenever any edit
// touches its edges, but an empty line is not featureless: its break bytes
// existed or were put in, just as a text line's bytes are (mapping the
// break [LineStart, next line's start) back through the inverse tells it).
// All eight pass on editor 753cd187: regressions of this branch.
func TestZZRevNewlineEmptyLineBesideAnEdit(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		var b strings.Builder
		for i := 1; i <= 30; i++ {
			if i == 5 {
				b.WriteString(nl) // line 5 (index 4): empty
				continue
			}
			fmt.Fprintf(&b, "line %02d%s", i, nl)
		}
		for _, c := range []struct {
			name string
			edit func(doc *Document)
		}{
			{"the line below cut", func(doc *Document) {
				s := doc.Buf.Snapshot().Text()
				rev3Agent(t, doc, s.LineStart(5), s.LineStart(6), "")
			}},
			{"a character typed at the line below's start", func(doc *Document) {
				s := doc.Buf.Snapshot().Text()
				rev3Agent(t, doc, s.LineStart(5), s.LineStart(5), "x")
			}},
			{"the line below rewritten", func(doc *Document) {
				s := doc.Buf.Snapshot().Text()
				rev3Agent(t, doc, s.LineStart(5), s.LineEnd(5), "LINE 06")
			}},
			{"a line put below it (an agent appending)", func(doc *Document) {
				s := doc.Buf.Snapshot().Text()
				rev3Agent(t, doc, s.LineStart(5), s.LineStart(5), "func New() {}"+nl)
			}},
		} {
			doc, ed, _, frame := rev3View(t, b.String(), false)
			frame()
			c.edit(doc)
			ed.sync()
			ls := ed.text.LineStart(4)
			if ed.text.LineEnd(4) != ls {
				t.Fatalf("%s: line 5 is not the empty line", c.name)
			}
			if !ed.SeenAsIs(ls, ls, false) {
				t.Errorf("%s (%q): the painted empty line 5, untouched, refused", c.name, nl)
			}
		}
	}
}
