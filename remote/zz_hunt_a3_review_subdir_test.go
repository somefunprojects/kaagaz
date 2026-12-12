package remote_test

import (
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/wire"
)

func runGitHuntA3(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := testgit.Command(dir, append([]string{
		"-c", "user.name=Test",
		"-c", "user.email=test@example.invalid",
		"-c", "commit.gpgsign=false",
	}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, out)
	}
}

// BIG: When remote/server.Server.Root is a subdirectory of a git repository,
// handleReviewLoad calls changeset.Load(ctx, s.canonRoot, base, "", opts) which
// diffs the entire enclosing git repository and returns repo-root-relative
// paths. As a result:
//  1. Confinement escape: modified files outside Server.Root (e.g.
//     ../secret/keys.txt) and their full old/new bytes are leaked over the wire.
//  2. Corrupt paths: files inside Server.Root are returned as "sub/app.go"
//     while remote.Client.LoadReview overwrites cs.Dir = c.root ("/remote/sub"),
//     making them resolve to nonexistent "/remote/sub/sub/app.go".
func TestZZHuntA3RemoteReviewSubdirConfinementAndPaths(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}

	tmp := t.TempDir()
	realTmp, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(realTmp, "repo")
	sub := filepath.Join(repo, "sub")
	secretDir := filepath.Join(repo, "secret")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(secretDir, 0o755); err != nil {
		t.Fatal(err)
	}

	runGitHuntA3(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(sub, "app.go"), []byte("package sub\nfunc V() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secretDir, "keys.txt"), []byte("OLD_OUTSIDE_SECRET\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitHuntA3(t, repo, "add", ".")
	runGitHuntA3(t, repo, "commit", "-q", "-m", "initial")

	// Modify both a file inside Server.Root (sub/app.go) and a file outside
	// Server.Root (secret/keys.txt).
	if err := os.WriteFile(filepath.Join(sub, "app.go"), []byte("package sub\nfunc V() int { return 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secretDir, "keys.txt"), []byte("NEW_OUTSIDE_SECRET\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         sub,
		WorkspaceID:  "ws-review-sub",
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	rc, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:      "/remote/sub",
		Workspace: wire.Workspace{ID: "ws-review-sub"},
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() { _ = srv.ServeStream(dctx, c2) }()
			return c1, nil
		},
		PingInterval: -1,
		BackoffMin:   5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()

	cs, _, err := rc.LoadReview(ctx, "", changeset.Options{})
	if err != nil {
		t.Fatalf("LoadReview: %v", err)
	}

	var gotPaths []string
	var sawApp, leakedSecret bool
	for _, f := range cs.Files {
		p := f.Path()
		gotPaths = append(gotPaths, p)
		if strings.Contains(p, "secret") || strings.Contains(string(f.New.Data), "OUTSIDE_SECRET") || strings.Contains(string(f.Old.Data), "OUTSIDE_SECRET") {
			leakedSecret = true
		}
		if p == "app.go" {
			sawApp = true
		}
	}
	if leakedSecret {
		t.Fatalf("review.load leaked file outside Server.Root=%s; cs.Dir=%q, files=%v", sub, cs.Dir, gotPaths)
	}
	if !sawApp {
		t.Fatalf("expected file inside Server.Root to be reported as \"app.go\" relative to cs.Dir=%q, got files=%v", cs.Dir, gotPaths)
	}
}
