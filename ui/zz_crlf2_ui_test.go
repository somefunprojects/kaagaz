package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Open question (d), through the real UI: lines deleted after the load,
// inside a reviewed item's window, are painted as a removed run. A press
// on a removed row's gutter opens a comment quoting that row of the base
// file. In a file with one lone '\r' above the run (an old Mac line end
// in a comment), the press is refused ("Base file changed — reload the
// review"); the same file without it is the control, CRLF and LF. The
// lone-CR cases fail on editor 67573d386 too (where CRLF also failed).
func TestZZCRLF2UICommentOnRunRemovedSinceLoad(t *testing.T) {
	for _, tc := range []struct{ name, eol, head string }{
		{"crlf", "\r\n", "// top\r\n"},
		{"lf", "\n", "// top\n"},
		{"crlf_lone_cr_above", "\r\n", "// top\rhalf\r\n"},
		{"lf_lone_cr_above", "\n", "// top\rhalf\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b strings.Builder
			b.WriteString(tc.head)
			for i := 1; i <= 6; i++ {
				fmt.Fprintf(&b, "keep %02d%s", i, tc.eol)
			}
			base := b.String() + "value 1" + tc.eol + "tail" + tc.eol
			disk := b.String() + "value 2" + tc.eol + "tail" + tc.eol
			l, s := chgLoop(t, map[string]string{"a.txt": base}, map[string]string{"a.txt": disk}, "a.txt")
			w := l.W
			s.size.Y = 3000
			for range 4 {
				s.frame()
			}
			// delete "keep 05" and "keep 06" (shown context of the item) in the buffer
			doc := w.Document()
			bs := doc.Buf.Snapshot()
			txt := bs.Text().String()
			a, z := strings.Index(txt, "keep 05"), strings.Index(txt, "value 2")
			if a < 0 || z < 0 {
				t.Fatal("premise: lines not found")
			}
			cs, err := change.New(bs.Text().Len(), change.Replace{Start: a, End: z})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
				t.Fatal(err)
			}
			s.settle()
			for range 4 {
				s.frame()
			}
			p, ok := w.CodeRemovedPoint("keep 06")
			if !ok {
				t.Fatal("premise: the removed row \"keep 06\" is not painted")
			}
			s.driver().Click(p, 1)
			s.frame()
			if w.comp == nil || w.comp.base == nil {
				t.Fatalf("a press on removed row \"keep 06\" opened no comment: %q", w.Message())
			}
			if got, want := w.comp.base.Quote, "keep 06"+tc.eol; got != want {
				t.Errorf("the comment on removed row \"keep 06\" quotes %q, want %q", got, want)
			}
		})
	}
}
