package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// A copy is new content at a new place (changeset: "shown as what it is to a
// reader"); its FileChange.Old is the copy's source, for presentation, not a
// base it is diffed against. A UTF-8 file copied from a Latin-1 source has no
// non-text base: it must not be shown as R81a's binary row.
func TestZZBBCopyOfLatin1SourceIsNotBinary(t *testing.T) {
	body := strings.Repeat("a line that stays the same in both files\n", 40)
	oldFiles := map[string]string{"data/src.txt": "caf\xe9\n" + body}
	newFiles := map[string]string{
		"data/src.txt":  "caf\xe9 changed\n" + body,
		"data/copy.txt": "café\n" + body,
	}
	doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
	var it *reviewdoc.Item
	for _, x := range doc.Items {
		if x.NewPath == "data/copy.txt" {
			it = x
		}
	}
	if it == nil {
		t.Fatal("premise: no item for data/copy.txt")
	}
	if fc := it.FileChange(); fc == nil || fc.Status != changeset.Copied {
		t.Skipf("premise: data/copy.txt is not detected as a copy (status %v)", fc.Status)
	}
	for e := range it.Excerpts {
		if f, ok := it.BinaryFacts(e); ok {
			t.Errorf("excerpt %d: a UTF-8 copy shown as a binary row %q", e, f)
		}
		if it.Excerpts[e].BinarySide(true) {
			t.Errorf("excerpt %d: a copy's source counted as its binary base", e)
		}
	}
	if a, _ := it.ChangedLines(); a == 0 {
		t.Errorf("ChangedLines added = 0, want the copy's %d lines", 41)
	}
}
