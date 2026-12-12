package remote_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/remote/server"
)

// review.head is documented (remote/review.go ReviewHead, remote/server
// DECISIONS 6) as "the commit HEAD currently names", and embed.New stores the
// answer as the pinned review base labelled "HEAD". When the server was
// started with Options.Base, handleReviewHead returns that string verbatim: a
// branch name such as "main" becomes the "pin", so every later review.load
// follows the branch as it moves, and the review is labelled HEAD while it is
// against something else.
func TestZZRevRemoteReviewHeadReturnsCommitNotRefName(t *testing.T) {
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "one")
	head := runGit(t, repo, "rev-parse", "HEAD")

	srv, err := server.New(server.Options{Root: repo, Base: "main", PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	client, ctx := zzRevConnect(t, srv, repo)

	resp, err := client.ReviewHead(ctx)
	if err != nil {
		t.Fatalf("ReviewHead: %v", err)
	}
	if resp.Head != head {
		t.Fatalf("ReviewHead = %+v; want the commit id %s (a pin must not be a moving name)", resp, head)
	}
}
