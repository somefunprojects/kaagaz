package remote_test

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/review/gitlist"
)

func startTestServerClient(t *testing.T, root string) *remote.Client {
	t.Helper()
	srv, err := server.New(server.Options{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	c, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/virtual/root",
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			a, b := net.Pipe()
			go func() {
				_ = srv.ServeStream(ctx, b)
				_ = b.Close()
			}()
			return a, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestRemoteGitBlame(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	p := filepath.Join(dir, "main.go")
	if err := os.WriteFile(p, []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "main.go")
	runGit(t, dir, "commit", "-q", "-m", "remote commit subject")

	// Also commit a >70 KiB file to exercise bulk frame streaming.
	big := strings.Repeat("func f() {}\n", 7000)
	if err := os.WriteFile(filepath.Join(dir, "big.go"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "big.go")
	runGit(t, dir, "commit", "-q", "-m", "add big")

	c := startTestServerClient(t, dir)
	b, err := c.Blame(context.Background(), "main.go", gitlist.DefaultBlameMaxBytes, true, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Lines) != 3 || b.Commits[b.Lines[0]].Summary != "remote commit subject" {
		t.Fatalf("unexpected remote blame: %+v", b)
	}
	if string(b.HeadText) != "package main\n\nfunc main() {}\n" {
		t.Fatalf("unexpected remote HeadText: %q", b.HeadText)
	}

	// Unchanged cache hit over the wire.
	b2, err := c.Blame(context.Background(), "main.go", gitlist.DefaultBlameMaxBytes, true, b.Head, b.BlobID)
	if err != nil {
		t.Fatal(err)
	}
	if !b2.Unchanged {
		t.Fatalf("expected Unchanged on second remote call, got %+v", b2)
	}

	// Bulk payload (>64 KiB) streams cleanly with verified SHA-256.
	bb, err := c.Blame(context.Background(), "big.go", gitlist.DefaultBlameMaxBytes, true, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(bb.Lines) != 7000 || bb.Commits[bb.Lines[0]].Summary != "add big" {
		t.Fatalf("unexpected bulk remote blame: lines=%d", len(bb.Lines))
	}

	// Non-git remote directory reports NotRepo cleanly.
	nonGit := t.TempDir()
	c2 := startTestServerClient(t, nonGit)
	nb, err := c2.Blame(context.Background(), "a.go", gitlist.DefaultBlameMaxBytes, false, "", "")
	if err != nil || !nb.NotRepo {
		t.Fatalf("non-git remote: b=%+v err=%v", nb, err)
	}
}
