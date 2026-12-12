package changeset

import (
	"testing"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/diffcore"
)

// A change of line endings is a conversion between LF and CR LF. A lone CR
// that comes or goes is content: it ends a line for some readers of a file
// and is a byte of the line for others (review/reviewdoc, ruling R36).
func TestLoneCRIsNotALineEndingChange(t *testing.T) {
	for _, c := range []struct {
		name, old, new string
		eol            bool
	}{
		{"LF to CR LF", "a\nb\n", "a\r\nb\r\n", true},
		{"CR LF to LF", "a\r\nb\r\n", "a\nb\n", true},
		{"a lone CR becomes LF", "echo a #\rrm -rf x\n", "echo a #\nrm -rf x\n", false},
		{"LF becomes a lone CR", "a\nb\nc\n", "a\rb\nc\n", false},
		{"a lone CR becomes CR LF", "a\rb\n", "a\r\nb\n", false},
		{"a final LF comes", "a\nb", "a\nb\n", false},
	} {
		r, err := diffcore.Diff(t.Context(), bytetext.New([]byte(c.old)), bytetext.New([]byte(c.new)), diffcore.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if got := isEOLOnly(r.Hunks); got != c.eol {
			t.Errorf("%s: line endings only = %v, want %v", c.name, got, c.eol)
		}
	}
}
