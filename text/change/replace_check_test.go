package change

import (
	"errors"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/rope"
)

// Check's one pass (many edits) agrees with the per-edit one: an offset
// inside a rune is refused, wherever it falls among the chunks.
func TestCheckWholeAgrees(t *testing.T) {
	s := strings.Repeat("aé", 40000) // é is 2 bytes: odd offsets after it split it
	doc := rope.FromString(s)
	var ok []Replace
	for i := 0; i+3 <= len(s) && len(ok) < 2*wholeEdits; i += 6 {
		ok = append(ok, Replace{Start: i, End: i + 3, Text: "x"})
	}
	set, err := New(len(s), ok...)
	if err != nil || set.Check(doc) != nil {
		t.Fatal(err, set.Check(doc))
	}
	for _, bad := range []int{2, len(ok) / 2, len(ok) - 1} {
		eds := append([]Replace(nil), ok...)
		eds[bad].End += 2 // inside é
		set, _ := New(len(s), eds...)
		if err := set.Check(doc); !errors.Is(err, ErrMismatch) {
			t.Fatalf("edit %d inside a rune: %v", bad, err)
		}
	}
}
