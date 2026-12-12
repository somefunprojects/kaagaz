package changeset_test

import (
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// R117 B words review: out/* with !out/keep/ does not ignore out/ (git
// tests a folder as a folder: "*" matches no empty name), so a .git git
// does not take for a repository below out/keep/ is a row, as anywhere
// else below a folder git calls empty. check-ignore asked "out/" said
// otherwise, and the row was dropped as ignored.
func TestR117bWordsStrayGitBelowReincludedFolder(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "out/*\n!out/keep/\n")
	f.write("a.txt", "a\n")
	f.commit()
	f.write("out/keep/y/.git/payload.sh", "evil\n")
	cs := f.load()
	fc := fileAt(cs, "out/keep/y/.git/")
	if fc == nil || len(fc.Changes) != 1 || fc.Changes[0].Kind != changeset.KindUnexamined {
		t.Fatalf("no unexamined row at out/keep/y/.git/: %q", rows(cs))
	}
}
