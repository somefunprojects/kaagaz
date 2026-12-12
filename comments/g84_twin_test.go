package comments

import (
	"strings"
	"testing"
)

// The other side of beside's rule (R84, never wrong): a comment near a
// file's end, with only a short suffix stored, is still found when the file
// changed far above it while the editor was closed: the suffix still runs
// to the file's end. And when the twin is the one the edit leaves, nothing
// of the context agrees: orphaned.
func TestG84TwinNearTheEnd(t *testing.T) {
	far := strings.Repeat("\tfiller()\n", 40)
	was := "func a() int {\n\treturn total\n}\n" + far + "func b() int {\n\tn++\n\treturn total\n}\n"
	for name, c := range map[string]struct {
		now    string
		orphan bool
	}{
		"edited far above: found": {strings.Replace(was, "func a()", "func aa()", 1), false},
		// its prefix changed and the twin's suffix is the same: which one is
		// not known, so it is said, not guessed
		"edited just above, a twin: orphaned":       {strings.Replace(was, "\tn++\n", "\tn += 2\n", 1), true},
		"its block deleted: orphaned, not the twin": {"func a() int {\n\treturn total\n}\n" + far, true},
	} {
		b, buf := g84Book(t), newBuf(was)
		if _, err := b.Attach("a.go", buf); err != nil {
			t.Fatal(err)
		}
		at := strings.LastIndex(was, "\treturn total")
		if _, err := b.Add("a.go", sel(buf, at, at+len("\treturn total")), "words", Human); err != nil {
			t.Fatal(err)
		}
		if err := b.Detach("a.go"); err != nil {
			t.Fatal(err)
		}
		if _, err := b.Attach("a.go", newBuf(c.now)); err != nil {
			t.Fatal(err)
		}
		if v := b.List("")[0]; (v.Status == Orphaned) != c.orphan {
			t.Errorf("%s: %s on %v", name, v.Status, v.Now)
		}
	}
}
