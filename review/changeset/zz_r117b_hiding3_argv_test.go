package changeset_test

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// R117 B hiding #5 re-check (attack 1, argv limit): below one hollow
// folder, 3900 folders (inside the 4096 bound) that each hold a .git git
// does not take for a repository. Every one goes to git as a pathspec on
// one ls-files command line, past the OS argument limit, and the whole
// review fails to load ("git was not found ... argument list too long;
// the review needs git 2.36 or later"). Want the stray rows, not a failed
// load.
func TestZZR117bHiding3ManyCandidatesPastArgvLoad(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	long := strings.Repeat("L", 200)
	for i := range 1300 {
		for _, q := range []string{"", "/" + long, "/" + long + "/" + long} {
			if err := os.MkdirAll(f.abs(fmt.Sprintf("h/%s%04d%s/.git", long, i, q)), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	cs, err := f.loadErr()
	if err != nil {
		t.Fatalf("the review does not load: %v", err)
	}
	if n := len(cs.Files); n != 3900 {
		t.Errorf("%d rows, want the 3900 stray .git rows", n)
	}
}
