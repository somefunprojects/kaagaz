package embed

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// TestZZMBReviewTextEarlyBaseGoneMatchesOpen verifies that when a host-supplied
// base commit is pruned from the repository, Show(ShowReview, AsText: true)
// before opening any file matches Show(ShowReview, AsText: true) after opening
// a file, reporting "Base commit <id> is gone from the repository".
func TestZZMBReviewTextEarlyBaseGoneMatchesOpen(t *testing.T) {
	root := baseRepo(t)
	gone := baseGit(t, root, "rev-parse", "HEAD")
	baseWrite(t, root, "a.go", sample+"// v2\n")
	baseGit(t, root, "commit", "-q", "-a", "--amend", "-m", "amended")
	baseGit(t, root, "reflog", "expire", "--expire=now", "--expire-unreachable=now", "--all")
	baseGit(t, root, "prune", "--expire=now")

	r, l := serveNoFile(t, Options{Root: root, Base: gone})
	c, err := dial(t, l, "ws-1", kgzWait)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), kgzWait)
	defer cancel()

	early, earlyErr := c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	r.open("a.go", Lines{})
	_ = r.reviewText()
	late, lateErr := c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})

	want := "Base commit " + gone[:12] + " is gone from the repository"
	if earlyErr != nil || lateErr != nil || !strings.Contains(late.Text, want) || early.Text != late.Text {
		t.Fatalf("ShowReview AsText mismatch for gone host base:\n  before = (%q, %v)\n  after  = (%q, %v)", early.Text, earlyErr, late.Text, lateErr)
	}
}
