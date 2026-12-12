package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// b3Items is every item of doc whose new or old path is p.
func b3Items(doc *reviewdoc.Doc, p string) []*reviewdoc.Item {
	var out []*reviewdoc.Item
	for _, it := range doc.Items {
		if it.NewPath == p || it.OldPath == p {
			out = append(out, it)
		}
	}
	return out
}

// b3Facts is every R81a row of the item.
func b3Facts(it *reviewdoc.Item) []string {
	var out []string
	for e := range it.Excerpts {
		if f, ok := it.BinaryFacts(e); ok {
			out = append(out, f)
		}
	}
	return out
}

// b3Body is n lines of ASCII text, then tail.
func b3Body(n int, tail string) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "a line of ordinary ascii text number %d\n", i)
	}
	return b.String() + tail
}

// A Latin-1 file renamed with a one-line edit. On editor its text took
// part in rename matching and it was one renamed item. The change set's
// similarity matching skips binary content (newSignature: "binary or huge
// content only matches exactly"), and Latin-1 is binary now: the rename
// must still be found, not split into a removed and an added file.
func TestZZB3RenamedLatin1EditStaysRename(t *testing.T) {
	lat := b3Body(40, "caf\xe9\n")
	lat2 := b3Body(40, "caf\xe9 changed\n")
	doc := buildReviewDocWithDeletes(t,
		map[string]string{"data/a.dat": lat},
		map[string]string{"data/a.dat": "\x00gone", "data/b.dat": lat2})
	its := b3Items(doc, "data/b.dat")
	if len(its) == 0 {
		t.Fatal("no item for data/b.dat")
	}
	fc := its[0].FileChange()
	if fc == nil || fc.Status != changeset.Renamed || fc.OldPath != "data/a.dat" {
		st := "nil"
		if fc != nil {
			st = fc.Status.String() + " from " + fc.OldPath
		}
		t.Errorf("data/a.dat → data/b.dat (40 equal lines, one edited): status %s, want renamed from data/a.dat; items %d for the old path",
			st, len(b3Items(doc, "data/a.dat")))
	}
}

// The owner's case: an agent moves a UTF-8 Go file and, editing it, writes
// one stray invalid byte. On editor it was one renamed item with its hunk.
func TestZZB3RenamedStrayByteGoStaysRename(t *testing.T) {
	var old, now strings.Builder
	old.WriteString("package p\n\n")
	now.WriteString("package p\n\n")
	for i := range 60 {
		fmt.Fprintf(&old, "func F%d() int { return %d }\n", i, i)
		if i == 30 {
			fmt.Fprintf(&now, "func F%d() int { return %d } // caf\xe9\n", i, i)
			continue
		}
		fmt.Fprintf(&now, "func F%d() int { return %d }\n", i, i)
	}
	doc := buildReviewDocWithDeletes(t,
		map[string]string{"src/a.go": old.String()},
		map[string]string{"src/a.go": "\x00gone", "src/b.go": now.String()})
	its := b3Items(doc, "src/b.go")
	if len(its) == 0 {
		t.Fatal("no item for src/b.go")
	}
	fc := its[0].FileChange()
	if fc == nil || fc.Status != changeset.Renamed {
		st := "nil"
		if fc != nil {
			st = fc.Status.String()
		}
		t.Errorf("src/a.go → src/b.go with one stray byte: status %s, want renamed; the old path has %d items of its own (rows %q)",
			st, len(b3Items(doc, "src/a.go")), b3Facts(its[0]))
	}
}
