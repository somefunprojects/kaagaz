package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// Review (keys-select): with the caret right before an opening quote or right
// after a closing quote, expand selects the quote character and then jumps
// straight to the whole line, skipping the quoted string (unlike brackets,
// where caret before "(" or after ")" expands to the bracket pair).
func TestNeonExpandFromQuoteEdge(t *testing.T) {
	text := "x := \"hello\" + y\n"
	qOpen := strings.IndexByte(text, '"')
	qClose := strings.LastIndexByte(text, '"')

	for _, tc := range []struct {
		name string
		at   int
	}{
		{"before opening quote", qOpen},
		{"after closing quote", qClose + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newHarness(t, text)
			x.doc.Path = "a.go"
			x.setSel(0, selection.Caret(tc.at))
			sawQuoted := false
			for range 10 {
				if x.doArgs("select.expand", Args{}) != Done {
					break
				}
				r := x.ed.Selections().Main()
				if text[r.From():r.To()] == `"hello"` {
					sawQuoted = true
					break
				}
			}
			if !sawQuoted {
				t.Fatalf("expanding from %s skipped %q", tc.name, `"hello"`)
			}
		})
	}
}
