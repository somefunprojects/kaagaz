package ui

import (
	"fmt"
	"strings"
	"testing"
)

// BIG (false red through the real UI; LF subcase is a regression vs editor 67573d386):
// A file with a lone '\r' immediately followed by '\r\n' ("// top\r\r\n")
// above a load-time changed line ("value 1" -> "value 2"): no post-load edit
// is needed. lfOnly collapses "\r\r\n" to "\r\n", shifting diffFile's BaseLine
// by 1 relative to bytetext.New(rawBase) in baseRows. Clicking removed row
// "value 1" in the gutter is refused with "Base file changed — reload the review".
func TestZZCRLF3UICommentBelowDoubleCRBeforeLF(t *testing.T) {
	for _, tc := range []struct{ name, eol string }{
		{"lf_below_cr_crlf", "\n"},
		{"crlf_below_cr_crlf", "\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b strings.Builder
			b.WriteString("// top\r\r\n")
			for i := 1; i <= 4; i++ {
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
			p, ok := w.CodeRemovedPoint("value 1")
			if !ok {
				t.Fatal("premise: removed row \"value 1\" is not painted")
			}
			s.driver().Click(p, 1)
			s.frame()
			if w.comp == nil || w.comp.base == nil {
				t.Fatalf("click on removed row \"value 1\" below \\r\\r\\n opened no comment: %q", w.Message())
			}
			if got, want := w.comp.base.Quote, "value 1"+tc.eol; got != want {
				t.Errorf("comment on removed row \"value 1\" quotes %q, want %q", got, want)
			}
		})
	}
}
