package changeset

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// TestThisRepository loads the change set between each pair of consecutive
// commits of this repository's history (the last 20), and the working tree
// against HEAD, and checks each with Verify and (for commits) CrossCheck. It
// skips when the sources are not a git checkout.
func TestThisRepository(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns git")
	}
	ctx := context.Background()
	out, err := testgit.Command("../..", "rev-list", "--max-count=20", "--first-parent", "HEAD").Output()
	if err != nil {
		t.Skip("not a git checkout")
	}
	commits := strings.Fields(string(out))
	check := func(name, base, target string) {
		start := time.Now()
		cs, err := Load(ctx, "../..", base, target, Options{Git: testGit})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		elapsed := time.Since(start)
		if err := cs.Verify(); err != nil && !errors.Is(err, ErrUnverifiable) {
			t.Errorf("%s: Verify: %v", name, err)
		}
		// The working tree may be edited while the test runs (agents work
		// in this repository), so it gets the self-contained checks only.
		if target != "" {
			if _, err := cs.CrossCheck(ctx); err != nil {
				t.Errorf("%s: CrossCheck: %v", name, err)
			}
		}
		n := 0
		for _, f := range cs.Files {
			n += len(f.Changes)
		}
		t.Logf("%s: %d files, %d changes, %v", name, len(cs.Files), n, elapsed.Round(time.Millisecond))
	}
	for i := 0; i+1 < len(commits); i++ {
		check(commits[i+1][:8]+".."+commits[i][:8], commits[i+1], commits[i])
	}
	check("HEAD..worktree", "HEAD", "")
}
