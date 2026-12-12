package remote_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/remote/server"
)

// review.head must reject invalid/nonexistent Options.Base values and objects
// that are not commits or trees (e.g. nonexistent full SHA, blob SHA, or an
// annotated tag pointing to a blob). ResolveID ignores Peel errors and returns
// the unpeeled/nonexistent SHA as a valid Head.
func TestZZRev2_ReviewHeadRejectsNonexistentSHAAndBlobSHA(t *testing.T) {
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "init")
	blobSHA := runGit(t, repo, "rev-parse", "HEAD:a.go")
	runGit(t, repo, "tag", "-a", "blobtag", "-m", "tag to blob", blobSHA)

	cases := []struct {
		name string
		base string
	}{
		{"nonexistent_sha", strings.Repeat("a", 40)},
		{"blob_sha", blobSHA},
		{"tag_to_blob", "blobtag"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, err := server.New(server.Options{Root: repo, Base: tc.base, PingInterval: -1})
			if err != nil {
				t.Fatal(err)
			}
			defer srv.Close()
			client, ctx := zzRevConnect(t, srv, repo)
			resp, err := client.ReviewHead(ctx)
			if err != nil {
				t.Fatalf("ReviewHead RPC error: %v", err)
			}
			if resp.Err == "" || resp.Head != "" {
				t.Fatalf("ReviewHead(Base=%q) = %+v, want non-empty Err and empty Head", tc.base, resp)
			}
		})
	}
}
