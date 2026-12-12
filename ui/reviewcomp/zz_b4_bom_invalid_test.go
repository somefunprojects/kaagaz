package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// Q4: a byte order mark put in or taken out of a text file that also holds
// an invalid byte (text under git's rule) is said somewhere: the head's
// "byte order mark changed" badge or the BOM escaped in the shown lines.
func TestZZB4BOMChangeWithInvalidByteIsSaid(t *testing.T) {
	const p = "data/f.txt"
	cases := []struct{ name, old, now string }{
		{"bom_added", "one\ncaf\xe9\nthree\n", "\xef\xbb\xbfone\ncaf\xe9\nthree\n"},
		{"bom_removed", "\xef\xbb\xbfone\ncaf\xe9\nthree\n", "one\ncaf\xe9\nthree\n"},
		{"bom_added_valid_control", "one\ncafe\nthree\n", "\xef\xbb\xbfone\ncafe\nthree\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := buildReviewDocWithDeletes(t, map[string]string{p: tc.old}, map[string]string{p: tc.now})
			src := New(&b4Buffers{docs: map[string]*view.Document{}})
			t.Cleanup(src.Close)
			opts := tintOpts(tintTheme())
			src.Update(doc, opts)
			snap := ubSettle(t, src, doc, opts)
			its := b3Items(doc, p)
			if len(its) == 0 {
				t.Fatal("no item: the BOM change is not in the review")
			}
			var heads []string
			for _, it := range its {
				heads = append(heads, bbItemHead(snap, it.Content))
			}
			text, _ := b4Shown(snap, doc, p)
			if !strings.Contains(strings.Join(heads, "|"), "byte order mark") && !strings.Contains(strings.ToUpper(text), "FEFF") {
				t.Errorf("BOM change not said: heads %q, shown %q", heads, text)
			}
		})
	}
}
