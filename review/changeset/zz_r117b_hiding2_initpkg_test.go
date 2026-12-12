package changeset_test

import "testing"

// R117 B hiding re-check (e5673713f), open question 2: `git init pkg` in
// a tracked folder is no row (ruled, TestR117bWalkNestedGitMetadataIsNoRow).
// Edit a tracked file in pkg too, and git lists a path below pkg, so
// strayGits counts pkg as entered and calls its .git stray "whatever it
// holds": a row that can never be ticked appears for the same repository,
// and the review can never be done. Git's own view of pkg/.git did not
// change (it skips a .git in a tracked folder either way).
func TestZZR117bHiding2InitPkgThenEditIsNoRow(t *testing.T) {
	for _, tc := range []struct{ name, path string }{
		{"edit a tracked file", "pkg/p.txt"},
		{"add a file", "pkg/new.txt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWalkFix(t)
			f.write("a.txt", "a\n")
			f.write("pkg/p.txt", "p\n")
			f.commit()
			f.git("init", "-q", "pkg")
			f.write(tc.path, "edited\n")
			cs := f.load()
			if fileAt(cs, "pkg/.git/") != nil {
				t.Fatalf("git init pkg is a row once a file in pkg changes: %q", rows(cs))
			}
		})
	}
}
