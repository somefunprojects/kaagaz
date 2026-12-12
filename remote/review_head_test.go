package remote_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/remote/server"
)

func TestReviewHeadResolvesBaseSpecsToCommitSHA(t *testing.T) {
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
	c1 := runGit(t, repo, "rev-parse", "HEAD")

	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n// two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "two")
	c2 := runGit(t, repo, "rev-parse", "HEAD")
	runGit(t, repo, "tag", "-a", "v1.0", "-m", "release", c2)

	cases := []struct {
		name string
		base string
		want string
	}{
		{"default_empty", "", c2},
		{"HEAD", "HEAD", c2},
		{"branch_name", "main", c2},
		{"parent_expr", "HEAD~1", c1},
		{"annotated_tag", "v1.0", c2},
		{"commit_sha", c1, c1},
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
				t.Fatalf("ReviewHead: %v", err)
			}
			if resp.Head != tc.want || resp.NotRepo || resp.Err != "" {
				t.Fatalf("ReviewHead(Base=%q) = %+v, want Head=%s", tc.base, resp, tc.want)
			}
		})
	}

	t.Run("not_repo_ignores_base", func(t *testing.T) {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		srv, err := server.New(server.Options{Root: dir, Base: "main", PingInterval: -1})
		if err != nil {
			t.Fatal(err)
		}
		defer srv.Close()
		client, ctx := zzRevConnect(t, srv, dir)
		resp, err := client.ReviewHead(ctx)
		if err != nil {
			t.Fatalf("ReviewHead: %v", err)
		}
		if !resp.NotRepo || resp.Head != "" {
			t.Fatalf("ReviewHead(non-repo, Base=main) = %+v, want NotRepo=true", resp)
		}
	})
}
