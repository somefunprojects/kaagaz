package changeset

import "testing"

// TestIsDotGitExact: only the byte-exact name ".git" is a .git unit, on any
// file system; case variants are worktree content (ruling B-d). Checks
// isDotGit directly, so it needs no case-sensitive mount.
func TestIsDotGitExact(t *testing.T) {
	for name, want := range map[string]bool{
		".git": true, ".Git": false, ".GIT": false, ".gIt": false, "git": false, ".git ": false, "x.git": false,
	} {
		if got := isDotGit(name); got != want {
			t.Errorf("isDotGit(%q) = %v, want %v", name, got, want)
		}
	}
}
