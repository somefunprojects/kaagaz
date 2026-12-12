package ui

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// MUST BE TRUE (the promise: a line is green exactly when it is an added
// line of the diff between the base and the buffer's text): a Go file with
// a byte order mark, base and now, one line changed near the top. The
// buffer holds the text without the mark (buffer.Format.BOM); the change
// set's bytes, base and target, hold it. The first line, "package b", is
// the same in both and is shown as context of the item: it must have
// neither the added tint nor the added bar. (A file tab's change marks
// trim the mark from the base, changediff.go; the tint does not.)
func TestZZTint3BOMFirstLineNotAdded(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	old := bom + "package b\n\nvar x1 = 1 // GONE b\n\nfunc F() int {\n\tx2 := 2\n\tx3 := 3\n\treturn x2\n}\n"
	neu := strings.Replace(old, "var x1 = 1 // GONE b", "var x1 = 10 // ADDED b", 1)
	r := newTintRigFiles(t, map[string]string{"b/b.go": old}, map[string]string{"b/b.go": neu}, 1)
	r.toTop()
	pkg := regexp.MustCompile(`package b\s*$`)
	var bad []string
	for i := range 4 {
		r.frame()
		miss, a, rm := r.c.check(r.w, "ADDED", "GONE")
		ov, n := r.c.over(r.w, pkg)
		if a == 0 || rm == 0 || n == 0 {
			t.Fatalf("premise: frame %d: %d added rows, %d tinted removed rows, %d package rows painted", i, a, rm, n)
		}
		if len(miss) > 0 {
			bad = append(bad, fmt.Sprintf("frame %d: added row %q unmarked", i, miss[0].text))
		}
		if len(ov) > 0 {
			bad = append(bad, fmt.Sprintf("frame %d: the unchanged first line is marked as added: %q", i, ov))
		}
	}
	if len(bad) > 0 {
		t.Fatal(strings.Join(bad, "\n"))
	}
}
