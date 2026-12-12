package embed

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// TestRevP3RemoteShowReviewAsTextBeforeOpen verifies that `dt review --text`
// (ShowRequest{Kind: ShowReview, AsText: true}) works over Options.Remote even
// before the host has called Editor.Open (before e.ctl is created).
func TestRevP3RemoteShowReviewAsTextBeforeOpen(t *testing.T) {
	remoteRepo := t.TempDir()
	runGitEmbed(t, remoteRepo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(remoteRepo, "app.go"), []byte("package app\n\nfunc Hello() string { return \"old\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitEmbed(t, remoteRepo, "add", "app.go")
	runGitEmbed(t, remoteRepo, "commit", "-m", "initial")
	if err := os.WriteFile(filepath.Join(remoteRepo, "app.go"), []byte("package app\n\nfunc Hello() string { return \"new\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	localStateDir := t.TempDir()
	virtualRoot := "/remote/host/project"

	srv, err := server.New(server.Options{
		Root:         remoteRepo,
		WorkspaceID:  "ws-rev-before-open",
		Machine:      "remote-box",
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	dtL := inproc.Listen("embed-dt-rev-before-open")
	defer dtL.Close()
	go func() { _ = srv.ServeDTListener(ctx, dtL) }()

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: virtualRoot,
		Dial: func(context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() { _ = srv.ServeStream(ctx, c2) }()
			return c1, nil
		},
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	fm := &fakeMaker{}
	ed, err := newEditor(Options{
		Root:     virtualRoot,
		Remote:   client,
		StateDir: localStateDir,
	}, fm.make)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		closeOK(t, ed)
		<-ed.Done()
	}()

	// Do NOT call ed.Open(...)! Immediately run `dt review --text`.
	rw, err := dtL.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dtClient, err := wire.NewClient(ctx, rw, wire.Options{
		Peer:      "dt-rev-before-open",
		Workspace: wire.Workspace{ID: "ws-rev-before-open"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer dtClient.Close()

	vi, err := dtClient.Show(ctx, wire.ShowRequest{
		Kind:   wire.ShowReview,
		AsText: true,
		From:   wire.Origin{Program: "dt review"},
	})
	if err != nil {
		t.Fatalf("dt review --text before Editor.Open failed: %v", err)
	}
	if !strings.Contains(vi.Text, "app.go") {
		t.Fatalf("expected app.go in review text, got:\n%s", vi.Text)
	}
	if !strings.Contains(vi.Text, "read by host") {
		t.Fatalf("expected \"read by host\" in review text, got:\n%s", vi.Text)
	}
}
