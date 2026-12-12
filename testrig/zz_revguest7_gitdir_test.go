package testrig

import "testing"

// R57: "loop" writes the file sections into the scratch workspace with
// ui.NewScratchWorkspace, which then makes .git itself. A section under .git
// lands inside the repository the loop reads: .git/commondir or
// .git/objects/info/alternates (review/gitobj follows both, absolute paths
// included) point the review at a repository outside the scenario's
// directory, e.g. the host checkout, whose contents then reach the frames
// and, under -update, the committed goldens. Read only, so SMALL; the class
// is "a scenario may name the rig's own metadata". inside() lets all of
// these through (APFS folds case, so .GIT is .git).
func TestZZRevGuest7SectionsStayOutOfGitDir(t *testing.T) {
	for _, name := range []string{".git/commondir", ".git/objects/info/alternates", ".GIT/commondir", "sub/../.git/x"} {
		_, err := ParseText("zz-revguest7-git.txt", "loop\n-- "+name+" --\n/Users/someone/code/repo/.git\n")
		if err == nil {
			t.Errorf("section %q (inside the loop's .git) was accepted", name)
		}
	}
}
