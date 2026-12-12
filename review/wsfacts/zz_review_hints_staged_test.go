package wsfacts

// Review of the promotion hints at f31225a (ruling R36: one review for
// crashes and wrong labels, none for completeness).

import (
	"path/filepath"
	"strings"
	"testing"
)

// wrong label: "staged and not committed" for an intent-to-add entry. In
// a second worktree the agent runs "git add -N notes.txt" (so that git
// diff shows the new file). git keeps an index entry with the empty blob
// and the intent-to-add flag; git diff --cached shows nothing staged and
// git status lists the file under "Changes not staged for commit". The
// index parser ignores the flag, so otherIndexes says, as an ONLY HERE
// finding, that a path is "staged and not committed ... added to the
// index".
func TestZZReviewHintsIntentToAddIsNotStaged(t *testing.T) {
	dir, c0 := zzM3cPushed(t)
	side := filepath.Join(t.TempDir(), "side")
	git(t, dir, "worktree", "add", "-q", "-b", "side", side)
	git(t, side, "push", "-q", "-u", "origin", "side")
	write(t, side, "notes.txt", "draft\n")
	git(t, side, "add", "-N", "notes.txt")
	if out := git(t, side, "diff", "--cached", "--name-only"); out != "" {
		t.Fatalf("fixture: git sees staged paths in side: %q", out)
	}
	f := gather(t, dir, c0)
	for _, p := range f.OnlyHere {
		if strings.Contains(p, "staged") {
			t.Errorf("nothing is staged in side (git diff --cached is empty; notes.txt is intent-to-add), and the facts say: %s", p)
		}
	}
}
