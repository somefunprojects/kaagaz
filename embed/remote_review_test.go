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

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

func runGitEmbed(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := testgit.Command(dir, args...)
	cmd.Env = testgit.Env("GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, out)
	}
}

func TestRemoteReviewEndToEndMarksAndDT(t *testing.T) {
	remoteRepo := t.TempDir()
	runGitEmbed(t, remoteRepo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(remoteRepo, "app.go"), []byte("package app\n\nfunc Greet() string {\n\treturn \"hello\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitEmbed(t, remoteRepo, "add", "app.go")
	runGitEmbed(t, remoteRepo, "commit", "-m", "initial")

	// Modify app.go in the remote working tree.
	if err := os.WriteFile(filepath.Join(remoteRepo, "app.go"), []byte("package app\n\nfunc Greet() string {\n\treturn \"hello remote\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Local StateDir and a virtual remote root that does NOT exist on local disk.
	localStateDir := t.TempDir()
	virtualRoot := "/remote/host/project"

	srv, err := server.New(server.Options{
		Root:         remoteRepo,
		WorkspaceID:  "ws-embed-rev",
		Machine:      "remote-box",
		PollInterval: 30 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	dtL := inproc.Listen("embed-dt-rev")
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

	openAndWaitReview := func() (*Editor, *ui.Workspace) {
		opened := make(chan Event, 8)
		fm := &fakeMaker{}
		ed, err := newEditor(Options{
			Root:     virtualRoot,
			Remote:   client,
			StateDir: localStateDir,
			OnEvent: func(ev Event) {
				if ev.Kind == EvOpened || ev.Kind == EvOpenFailed {
					opened <- ev
				}
			},
		}, fm.make)
		if err != nil {
			t.Fatal(err)
		}
		if err := ed.Attach(0); err != nil {
			t.Fatal(err)
		}
		if err := ed.Open("app.go", Lines{From: 1, To: 1}); err != nil {
			t.Fatal(err)
		}
		select {
		case ev := <-opened:
			if ev.Kind != EvOpened || ev.Path != "app.go" {
				t.Fatalf("expected EvOpened app.go, got %+v", ev)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for EvOpened")
		}
		// a review not shown does no work (front, 2026-11-26): show it
		if err := ed.Run(CmdReviewPane); err != nil {
			t.Fatal(err)
		}
		ws := ed.cl.ws.Load()
		if ws == nil {
			t.Fatal("expected workspace to be created")
		}
		if off := ws.ReviewUnavailable(); off != "" {
			t.Fatalf("expected ReviewUnavailable() == \"\", got %q", off)
		}
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			var items []ui.ReviewItem
			done := make(chan struct{})
			ed.cl.do(func(_ port.Host, w *ui.Workspace) {
				items = w.ReviewItems()
				close(done)
			})
			<-done
			if len(items) > 0 {
				return ed, ws
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("timed out waiting for remote review to load")
		return nil, nil
	}

	ed1, _ := openAndWaitReview()

	// 1. Verify dt review --text over ServeDTListener returns the remote review text.
	rw, err := dtL.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dtClient, err := wire.NewClient(ctx, rw, wire.Options{
		Peer:      "dt-rev-test",
		Workspace: wire.Workspace{ID: "ws-embed-rev"},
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
		t.Fatalf("dt review --text: %v", err)
	}
	if !strings.Contains(vi.Text, "read by host") {
		t.Fatalf("expected \"read by host\" in dt review --text, got:\n%s", vi.Text)
	}
	if strings.Contains(vi.Text, claim.NotCovered) {
		t.Fatalf("unexpected NotCovered banner in dt review --text:\n%s", vi.Text)
	}
	if !strings.Contains(vi.Text, "app.go") {
		t.Fatalf("expected app.go in dt review --text, got:\n%s", vi.Text)
	}

	// 2. Record a mark locally (via ReviewComposite/Doc -> marks.json in localStateDir).
	markDone := make(chan error, 1)
	ed1.cl.do(func(_ port.Host, w *ui.Workspace) {
		doc := w.ReviewComposite().Doc
		if doc == nil || len(doc.Items) == 0 {
			markDone <- os.ErrNotExist
			return
		}
		it := doc.Items[0]
		markDone <- ed1.marks.Put(reviewdoc.Mark{
			Scope:   doc.Scope,
			Content: it.Content,
			Old:     it.Old,
			New:     it.New,
			Title:   it.Header.Title,
			At:      time.Now().UTC(),
		})
	})
	if err := <-markDone; err != nil {
		t.Fatalf("persist local mark: %v", err)
	}
	// 3. Close ed1 and reopen ed2 against the same localStateDir -> mark persists!
	// The store writes behind the mark (Stage 0): Close's work flushes it
	// before StateDir is let go, so the file is there once Done.
	ed1.Close()
	<-ed1.Done()
	if _, err := os.Stat(filepath.Join(localStateDir, "marks.json")); err != nil {
		t.Fatalf("expected local StateDir/marks.json to exist after Close: %v", err)
	}

	ed2, _ := openAndWaitReview()
	defer func() {
		ed2.Close()
		<-ed2.Done()
	}()

	var items []ui.ReviewItem
	checkDone := make(chan struct{})
	ed2.cl.do(func(_ port.Host, w *ui.Workspace) {
		items = w.ReviewItems()
		close(checkDone)
	})
	<-checkDone
	if len(items) == 0 || items[0].State != "reviewed" {
		t.Fatalf("expected persisted reviewed mark after restart, got %+v", items)
	}
}
