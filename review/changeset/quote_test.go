package changeset

import (
	"testing"
)

// TestQuoteEscapesEverythingInvisible: a path in a message never carries a
// C1 control, a bidi control or another invisible character raw (review 4:
// only C0 and DEL were quoted).
func TestQuoteEscapesEverythingInvisible(t *testing.T) {
	bad := []rune{0x1b, 0x7f, 0x9b, 0x85, 0x202e, 0x2066, 0x200b, 0xad, 0xfeff, 0x2028, 0x061c}
	isBad := map[rune]bool{0xfffd: true}
	for _, r := range bad {
		isBad[r] = true
	}
	for _, r := range bad {
		s := "a" + string(r) + "b"
		for _, got := range quote(s) {
			if isBad[got] {
				t.Errorf("quote(%q) = %q keeps %U raw", s, quote(s), got)
			}
		}
	}
	if q := quote("a\xffb"); q != `"a\xffb"` {
		t.Errorf("quote of invalid UTF-8: %s", q)
	}
	if q := quote("plain/path é.go"); q != "plain/path é.go" {
		t.Errorf("quote changed a plain path: %q", q)
	}
}
