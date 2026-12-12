package changeset_test

import (
	"testing"
	"time"
)

// Round 2 review (Opus 5.5) of the re-list. A new untracked folder that
// holds only an ignored folder (node_modules/) which in turn holds a git
// checkout (a dependency installed from git) is new in git's Hollow, and
// holdsGit finds the ignored .git below it and tears the load. A fresh
// load of the same tree shows no row there (strayGits asks git, and an
// ignored folder is no row): only ignored files were added, which the
// re-list does not compare, so the tear is false. The same class: a new
// hollow folder holding more than maxHollowDirs ignored folders tears
// (holdsGit's "unsure").
func TestZZRev2RelistIgnoredCloneInNewFolderNoTear(t *testing.T) {
	f := relistFix(t)
	f.write(".gitignore", "node_modules/\n")
	f.git("add", ".gitignore")
	f.git("commit", "-qm", "ignore")
	time.Sleep(20 * time.Millisecond)
	cs, g := relistNewLoad(t, f, func() {
		f.write("f.txt", "agent\n") // late: the load lists again
		f.write("web/node_modules/dep/.git/HEAD", "ref: refs/heads/main\n")
	})
	if g.lists < 2 {
		t.Fatalf("git listed %d times: the load did not list again", g.lists)
	}
	fresh := f.load()
	if fresh.Torn || fileAt(fresh, "web/") != nil {
		t.Fatalf("fresh load of the same tree: torn %v rows %q (the premise is that it shows nothing at web/)", fresh.Torn, rows(fresh))
	}
	if cs.Torn {
		t.Errorf("torn over ignored files only (a fresh load shows nothing there): %q %q", rows(cs), cs.Warnings)
	}
}
