package changeset_test

import (
	"os"
	"testing"
)

// R117 B hiding re-check (e5673713f), open question 1: isRepo trims
// \v and \f after "ref:" in HEAD (strings.TrimLeft " \t\n\r\v\f"); git's
// validate_headref skips only its own isspace (" \t\n\r", ctype.c: 11 and
// 12 are not GIT_SPACE). So git does not take h/d for a repository (it
// does not list h/d/; h is hollow), while isRepo does, and the .git
// below the hollow folder, with what it holds, is no row.
func TestZZR117bHiding2HeadSpaceGitRejects(t *testing.T) {
	for _, tc := range []struct{ name, head string }{
		{"vertical tab", "ref:\vrefs/heads/main\n"},
		{"form feed", "ref:\frefs/heads/main\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWalkFix(t)
			f.write("a.txt", "a\n")
			f.commit()
			f.write("h/d/.git/HEAD", tc.head)
			for _, d := range []string{"h/d/.git/objects", "h/d/.git/refs"} {
				if err := os.MkdirAll(f.abs(d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			f.write("h/d/.git/payload.sh", "evil\n")
			if out := f.git("ls-files", "-o", "--exclude-standard"); out != "" {
				t.Skipf("git took h/d for a repository here: %q", out)
			}
			shownOrRefused(t, f.load(), "h/d/.git/")
		})
	}
}

// The same with a HEAD that is a symbolic link to " refs/heads/main"
// (leading space): git's validate_headref wants the link's target to
// start with "refs/"; small() returns "ref:" + target and isRepo trims
// the space.
func TestZZR117bHiding2HeadLinkSpaceGitRejects(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	for _, d := range []string{"h/d/.git/objects", "h/d/.git/refs"} {
		if err := os.MkdirAll(f.abs(d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(" refs/heads/main", f.abs("h/d/.git/HEAD")); err != nil {
		t.Fatal(err)
	}
	f.write("h/d/.git/payload.sh", "evil\n")
	if out := f.git("ls-files", "-o", "--exclude-standard"); out != "" {
		t.Skipf("git took h/d for a repository here: %q", out)
	}
	shownOrRefused(t, f.load(), "h/d/.git/")
}
