package reviewdoc

import (
	"strings"
	"testing"
	"unicode"

	"github.com/somefunprojects/kaagaz/internal/display"
)

// The review encoding leaves no rune raw that internal/display's rule
// calls unsafe, over every code point, nor a mark on a path separator.
func TestEncodeFollowsTheDisplayRule(t *testing.T) {
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if r >= 0xd800 && r < 0xe000 || r == '\t' {
			continue
		}
		out := escape("a" + string(r) + "/" + string(r) + "b")
		n := strings.Count(out, string(r))
		if display.Unsafe(r) && n > 0 || unicode.Is(unicode.M, r) && n > 1 {
			t.Fatalf("U+%04X shown raw: %+q", r, out)
		}
	}
}
