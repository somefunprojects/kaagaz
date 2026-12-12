package reviewcomp

import (
	"strings"
	"testing"
)

// A NUL past the first 8000 bytes of a UTF-8 file: text by the one rule
// (the change set's, git's), a line diff in the pane. The review read as
// text by an agent (`kgz review text`: LinesShortBinary) must say the same
// change as lines, not "binary, N bytes" for the hunk that holds the NUL
// (reviewdoc.binarySide looks for a NUL anywhere in the part).
func TestZZB3LateNulReviewTextIsLines(t *testing.T) {
	head := "package p\n\n" + strings.Repeat("// filler line of ascii text\n", 320)
	old := head + "func A() int { return 1 }\n"
	now := head + "func A() int { return 2 } // \x00\n"
	if len(head) < 8000 {
		t.Fatalf("premise: head %d bytes", len(head))
	}
	doc := buildReviewDocWithDeletes(t, map[string]string{"src/late.go": old}, map[string]string{"src/late.go": now})
	its := b3Items(doc, "src/late.go")
	if len(its) == 0 {
		t.Fatal("no item")
	}
	for _, it := range its {
		if f := b3Facts(it); len(f) != 0 {
			t.Fatalf("premise: the pane calls it binary: %q", f)
		}
		for _, l := range it.LinesShortBinary() {
			if strings.Contains(l.Text, "binary, ") {
				t.Errorf("review text says %q for a text hunk the pane shows as lines", l.Text)
			}
		}
	}
}
