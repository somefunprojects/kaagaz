package claim

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Ruling R25: every form that states what a review covers says that
// changes outside this worktree are invisible to it, in one wording.
func TestEveryFormSaysOutsideTheWorktreeIsInvisible(t *testing.T) {
	for _, c := range []Claim{{}, {Base: changeset.Rev{ID: "a", Tree: "b", Source: changeset.SourceRepository}},
		{Base: changeset.Rev{ID: "a", Tree: "b", Spec: "HEAD", ByName: true, Source: changeset.SourceRepository}}} {
		if s := Short(c, plain); !strings.HasSuffix(s, WorktreeShort) { // Short's form of it (editor speak, 2026-12-01)
			t.Errorf("Short does not end with the worktree sentence: %q", s)
		}
		l := LongForm(c, plain).Lines()
		if !strings.HasPrefix(l[len(l)-1], "outside the claim: "+Worktree) {
			t.Errorf("LongForm does not end with the worktree sentence: %q", l)
		}
	}
}
