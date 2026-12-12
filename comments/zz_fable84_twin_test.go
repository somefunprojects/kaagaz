package comments

// Independent review of job G (R84, never wrong). Attach's "one whole side of the
// stored context stands" (beside) is no evidence where that side is short:
// a comment near the file's end has a suffix of a few bytes ("\n}\n"), and
// one near its top a prefix of a few. Every Go function ends alike. With the
// commented line deleted while the file was closed, the comment is placed on
// the twin in another function and reads "moved": the harness is told the
// person commented on lines they never did.

import (
	"strings"
	"testing"
)

func TestZZFable84AttachTwinByAShortSide(t *testing.T) {
	far := strings.Repeat("\tfiller()\n", 40)
	for name, c := range map[string]struct{ was, now string }{
		// the person comments on the last function's return; the agent
		// deletes that function while the editor is closed
		"the last function deleted (short suffix)": {
			"func a() int {\n\treturn total\n}\n" + far + "func b() int {\n\tn++\n\treturn total\n}\n",
			"func a() int {\n\treturn total\n}\n" + far,
		},
		// the person comments on the first function's second line; the agent
		// deletes that function while the editor is closed
		"the first function deleted (short prefix)": {
			"{\n\ttwin()\n\tone()\n}\n" + far + "{\n\ttwin()\n\ttwo()\n}\n",
			far + "{\n\ttwin()\n\ttwo()\n}\n",
		},
	} {
		quote := "\treturn total"
		first := false
		if strings.Contains(c.was, "twin()") {
			quote, first = "\ttwin()", true
		}
		b, buf := g84Book(t), newBuf(c.was)
		if _, err := b.Attach("a.go", buf); err != nil {
			t.Fatal(err)
		}
		at := strings.LastIndex(c.was, quote)
		if first {
			at = strings.Index(c.was, quote)
		}
		if _, err := b.Add("a.go", sel(buf, at, at+len(quote)), "words", Human); err != nil {
			t.Fatal(err)
		}
		if err := b.Detach("a.go"); err != nil {
			t.Fatal(err)
		}
		if _, err := b.Attach("a.go", newBuf(c.now)); err != nil {
			t.Fatal(err)
		}
		if v := b.List("")[0]; v.Status != Orphaned {
			t.Errorf("%s: the commented line is gone, yet the comment is %s on %v (as commented: %v): another function's line", name, v.Status, v.Now, v.Anchor.Lines)
		}
	}
}
