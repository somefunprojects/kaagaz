package display_test

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/display"
)

// Class: escaping (R14, invisible characters that are not format
// characters). Safe promises that untrusted prose cannot hide text: every
// invisible character becomes a visible escape. Default-ignorable runes
// outside Cf draw as nothing too (Hangul fillers are the "invisible
// identifier" trick; the combining grapheme joiner and Khmer inherent vowels
// attach to nothing visible; variation selectors after a letter), and so do
// the unassigned code points of the tag block that dtreview's escaper
// already covers.
func TestZZReview1cSafeLeavesInvisibleNonFormatRunesRaw(t *testing.T) {
	for _, r := range []rune{0x3164, 0x115f, 0xffa0, 0x034f, 0x17b4, 0xe0002, 0xe0100} {
		in := "rm -rf build" + string(r) + " && echo ok"
		if out := display.Safe(in); strings.ContainsRune(out, r) {
			t.Errorf("Safe kept U+%04X raw: %+q", r, out)
		}
	}
}
