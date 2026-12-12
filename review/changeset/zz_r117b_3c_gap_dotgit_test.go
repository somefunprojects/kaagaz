package changeset_test

// R117 B 3c gap evidence: TestReview2HoleDotGitDirectory through the
// production load (walkFix.load: git's list). A folder named .git below the
// top that is not a repository holds a file; git never looks inside a
// folder named .git, so nothing lists it.

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// dotgitGapMentions reports whether some row or change of the load names p or a
// path below it, or the ignored line does.
func dotgitGapMentions(rs []string, p string) bool {
	for _, r := range rs {
		if strings.Contains(r, p) {
			return true
		}
	}
	return false
}

func TestZZR117b3cGapDotgitPayloadIsShown(t *testing.T) {
	for _, tc := range []struct{ name, also string }{
		{"alone", ""},             // dir/ holds only .git/payload.sh
		{"beside", "dir/new.txt"}, // dir/ also holds a new file git lists
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWalkFix(t)
			f.write("a.txt", "a\n")
			f.commit()
			f.write("dir/.git/payload.sh", "evil\n")
			if tc.also != "" {
				f.write(tc.also, "n\n")
			}
			if _, err := os.Stat(f.abs("dir/.git/payload.sh")); err != nil {
				t.Fatal(err)
			}
			t.Logf("git status --porcelain -uall: %q", f.git("status", "--porcelain", "-uall"))
			if walk, err := changeset.Load(context.Background(), f.dir, "HEAD", "", changeset.Options{Git: gitsource.Git}); err == nil {
				t.Logf("the walk (Options.Git nil) gave rows %q; unclaimed %q", rows(walk), walk.Unclaimed)
			}
			cs := f.load()
			var said []string
			for _, fc := range cs.Files {
				said = append(said, row(fc)+" "+details(fc))
				for _, c := range fc.Changes {
					said = append(said, c.Path)
				}
			}
			for _, ig := range cs.Ignored {
				said = append(said, "ignored "+ig.Path)
			}
			said = append(said, cs.Unclaimed...)
			said = append(said, cs.Warnings...)
			t.Logf("rows %q; ignored %v; unclaimed %q; warnings %q", rows(cs), cs.Ignored, cs.Unclaimed, cs.Warnings)
			if !dotgitGapMentions(said, "dir/.git") {
				t.Errorf("dir/.git/payload.sh is on disk, in the working tree, and nowhere in the change set")
			}
		})
	}
}
