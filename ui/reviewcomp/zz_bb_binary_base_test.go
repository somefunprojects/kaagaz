package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// A valid UTF-8 Go file with one stray NUL past byte 8000, unchanged on both
// sides, is text by the change set's own rule (changeset.IsBinary, as git
// decides): it is diffed into hunks. An edit near the top must stay visible
// as a diff: hiding it behind "bytes not shown" is a false hiding (worse than
// painting). On editor it painted green/red from the whole-file diff.
func TestZZBBLateNulTextKeepsItsDiff(t *testing.T) {
	tail := strings.Repeat("// filler line of ascii text\n", 320) + "var s = \"a\x00b\"\n"
	oldFiles := map[string]string{"src/nul.go": "package p\n\nfunc A() int { return 1 }\n" + tail}
	newFiles := map[string]string{"src/nul.go": "package p\n\nfunc A() int { return 2 }\n" + tail}
	if changeset.IsBinary([]byte(oldFiles["src/nul.go"])) {
		t.Fatal("premise: the change set calls this file text (NUL past byte 8000)")
	}
	doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
	var it *reviewdoc.Item
	for _, x := range doc.Items {
		if x.NewPath == "src/nul.go" {
			it = x
		}
	}
	if it == nil {
		t.Fatal("premise: no item for src/nul.go")
	}
	if a, r := it.ChangedLines(); a != 1 || r != 1 {
		t.Errorf("ChangedLines = +%d -%d, want +1 -1 (one edited line of a text file)", a, r)
	}
	for e := range it.Excerpts {
		if f, ok := it.BinaryFacts(e); ok {
			t.Errorf("excerpt %d: text file shown as binary row %q", e, f)
		}
	}

	d := view.NewDocument(newFiles["src/nul.go"], buffer.Options{})
	t.Cleanup(d.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"src/nul.go": d}})
	t.Cleanup(src.Close)
	snap := src.Update(doc, tintOpts(tintTheme()))
	if head := bbItemHead(snap, it.Content); strings.Contains(head, reviewdoc.BytesNotShown) {
		t.Errorf("text file with a late NUL hidden behind R81a's row: head %q", head)
	}
	if ft := src.tints[d]; ft == nil || ft.noBase || len(ft.at(d.Buf.Snapshot())) == 0 {
		t.Errorf("text file with a late NUL lost its green paint: tint %+v", ft)
	}
}
