package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// SMALL. A link's target is said whole (display.SafeLine has no bound): a
// 990-byte target makes a 1000-rune row. The pane's notes are otherwise
// held to 140 runes (ui/r77_items_test.go) and its "why" rows are cut
// with "…".
func TestZZRev3RowWordsLongLinkTarget(t *testing.T) {
	r := newRev3Repo(t)
	r.write("keep.txt", "k\n", 0o644)
	r.link(strings.Repeat("abcdefghij/", 60), "old_link")
	base := gitCommitBase(t, r.root)
	long := strings.Repeat("abcdefghij/", 90)
	r.link(long, "long_link")
	r.link(long, "old_link")
	more, all := r.pane(base, changeset.Options{})
	for view, notes := range map[string]map[string][]string{"more": more, "all": all} {
		for _, p := range []string{"long_link", "old_link"} {
			if len(notes[p]) == 0 {
				t.Fatalf("%s: premise: no rows for %s", view, p)
			}
			for _, w := range notes[p] {
				if n := len([]rune(w)); n > 140 {
					t.Errorf("%s: %s: a row of %d runes: %.60q…", view, p, n, w)
				}
			}
		}
	}
}

// SMALL. An excerpt's Detail is appended whole (project.go:2521): git rm
// --cached on a submodule makes an "unreadable, the base records a
// submodule here (commit <40 hex>), and no object store ..." row of about
// 270 runes, not a terse label.
func TestZZRev3RowWordsLongDetail(t *testing.T) {
	r := newRev3Repo(t)
	r.write("keep.txt", "k\n", 0o644)
	base1 := gitCommitBase(t, r.root)
	r.git("update-index", "--add", "--cacheinfo", "160000,"+base1+",sub")
	r.git("commit", "-q", "-m", "sub")
	r.write("sub/.keep", "", 0o644)
	base := strings.TrimSpace(r.git("rev-parse", "HEAD"))
	r.git("rm", "--cached", "-q", "sub")
	more, all := r.pane(base, changeset.Options{})
	for view, notes := range map[string]map[string][]string{"more": more, "all": all} {
		if len(notes["sub/"]) == 0 {
			t.Fatalf("%s: premise: no rows for sub/: %q", view, notes)
		}
		for _, w := range notes["sub/"] {
			if n := len([]rune(w)); n > 140 {
				t.Errorf("%s: a row of %d runes: %.80q…", view, n, w)
			}
		}
	}
}

// SMALL (pre-existing, not rowWords): the pane says "1 changed lines".
func TestZZRev3RowWordsOneChangedLines(t *testing.T) {
	r := newRev3Repo(t)
	r.write("keep.txt", "k\n", 0o644)
	base := gitCommitBase(t, r.root)
	r.write("new1.txt", "1\n", 0o644)
	for _, h := range r.heads(base, changeset.Options{}) {
		if strings.Contains(h, " 1 changed lines") {
			t.Errorf("plural for one: %q", h)
		}
	}
}
