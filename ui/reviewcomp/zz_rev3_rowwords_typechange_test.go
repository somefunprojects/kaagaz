package reviewcomp

import (
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// BIG (promise: "type changes by each side's real kind"). A file too large
// to show replaced by a link, or a link by such a file: the change set takes
// the more opaque side's kind (content.go opacity: Huge > Symlink), so the
// excerpt's Content is Huge and rowWords (project.go:2503, KindReplace
// default) says "changed, too large to show" for both. The link side is a
// few bytes; the row never says it is a link now, nor that the link is now
// a file.
func TestZZRev3RowWordsHugeLinkTypeChange(t *testing.T) {
	r := newRev3Repo(t)
	huge := strings.Repeat("h\n", 1500)
	r.write("huge2l", huge, 0o644)
	r.link("x", "l2huge")
	base := gitCommitBase(t, r.root)
	r.link("t", "huge2l")
	r.write("l2huge", huge, 0o644)
	more, all := r.pane(base, changeset.Options{HugeBytes: 2000})
	for view, notes := range map[string]map[string][]string{"more": more, "all": all} {
		if !slices.Contains(notes["huge2l"], "link now → t") {
			t.Errorf("%s: a huge file become a link does not say so: %q", view, notes["huge2l"])
		}
		if !slices.ContainsFunc(notes["l2huge"], func(s string) bool { return strings.HasPrefix(s, "now a file") }) {
			t.Errorf("%s: a link become a huge file does not say so: %q", view, notes["l2huge"])
		}
	}
}

// SMALL. A link replaced by an empty file says "now a file, 0 lines"
// (project.go:2501, linesWord(countLines(nil))); every other whole side
// that holds nothing says "empty" ("new file, empty", "deleted, empty").
func TestZZRev3RowWordsLinkToEmptyFile(t *testing.T) {
	r := newRev3Repo(t)
	r.link("x", "l2e")
	base := gitCommitBase(t, r.root)
	r.write("l2e", "", 0o644)
	more, all := r.pane(base, changeset.Options{})
	for view, notes := range map[string]map[string][]string{"more": more, "all": all} {
		if slices.Contains(notes["l2e"], "now a file, 0 lines") || !slices.Contains(notes["l2e"], "now a file, empty") {
			t.Errorf("%s: want \"now a file, empty\": %q", view, notes["l2e"])
		}
	}
}

// SMALL (BinaryFacts, not rowWords, but a whole-file row of the pane): a
// binary file replaced by a link says "binary → text"; the new side is a
// link, not text.
func TestZZRev3RowWordsBinaryToLinkSaysText(t *testing.T) {
	r := newRev3Repo(t)
	r.write("b2l", "a\x00b", 0o644)
	base := gitCommitBase(t, r.root)
	r.link("t", "b2l")
	for _, h := range r.heads(base, changeset.Options{}) {
		if strings.Contains(h, "binary → text") {
			t.Errorf("a binary file become a link is called text: %q", h)
		}
	}
}
