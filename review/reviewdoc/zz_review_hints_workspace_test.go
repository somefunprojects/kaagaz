package reviewdoc

// Review of the promotion hints at f31225a (ruling R36: one review for
// crashes and wrong labels, none for completeness).

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

// wrong label: "its commits exist only here" for commits a remote has.
// wsfacts sets NoUpstream for a detached HEAD or a branch with no upstream
// configured and documents it as "not known to exist anywhere but this
// repository"; WorkspaceLines words it as the known fact "NOT PUSHED ...
// its commits exist only here, N since the base". Here HEAD is exactly
// origin/main (pushed, git branch -r --contains says so), and the review
// says its two commits since the base exist only on this machine.
func TestZZReviewHintsPushedCommitsAreNotOnlyHere(t *testing.T) {
	for _, c := range []struct {
		name string
		move []string
	}{
		{"detached at the pushed commit", []string{"checkout", "-q", "--detach"}},
		{"new branch with no upstream at the pushed commit", []string{"switch", "-q", "--no-track", "-c", "topic"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := zzM3Repo(t)
			remote := filepath.Join(t.TempDir(), "remote.git")
			zzM3Git(t, dir, "init", "-q", "--bare", remote)
			zzM3Write(t, dir, "a.go", "package a\n\nconst A = 0\n")
			zzM3Git(t, dir, "add", "-A")
			zzM3Git(t, dir, "commit", "-q", "-m", "c0")
			base := zzM3Git(t, dir, "rev-parse", "HEAD")
			for i, v := range []string{"1", "2"} {
				zzM3Write(t, dir, "a.go", "package a\n\nconst A = "+v+"\n")
				zzM3Git(t, dir, "commit", "-q", "-am", "c"+string(rune('1'+i)))
			}
			zzM3Git(t, dir, "remote", "add", "origin", remote)
			zzM3Git(t, dir, "push", "-q", "-u", "origin", "main")
			zzM3Git(t, dir, c.move...)
			head := zzM3Git(t, dir, "rev-parse", "HEAD")
			if out := zzM3Git(t, dir, "branch", "-r", "--contains", head); !strings.Contains(out, "origin/main") {
				t.Fatalf("fixture: origin/main does not hold HEAD: %q", out)
			}
			cs, err := changeset.Load(context.Background(), dir, base, "", changeset.Options{Git: gitsource.Git})
			if err != nil {
				t.Fatal(err)
			}
			f := wsfacts.Gather(context.Background(), cs)
			id := func(s string) string { return s }
			for _, l := range WorkspaceLines(f, id, id) {
				if strings.Contains(l, "only here") || strings.Contains(l, "NOT PUSHED") || strings.Contains(l, "ONLY HERE") {
					t.Errorf("HEAD %.7s is on origin/main, and the review says: %s", head, l)
				}
			}
		})
	}
}
