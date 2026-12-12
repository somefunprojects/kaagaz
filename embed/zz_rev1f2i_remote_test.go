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

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/ui"
)

// SERIOUS: On a remote editor (Options.Remote != nil), FileChanged for a
// plain new file ("brandnew.txt") NEVER marks "changed since loaded" /
// "WITHDRAWN" — it leaves the review stuck in "checking for changes…"
// (rv.unsure=true). Root cause: remote.Client.loadReview stores the server
// ReviewID in a map keyed by *changeset.ChangeSet pointer (c.rememberReview),
// then ui/review.go calls ledger.Build(gounits.SplitWith(cs, an)) which
// allocates a shallow copy (&out) with a different pointer. Every
// lookAtTree / lookForUnaccounted passes rv.load.ChangeSet (&out) to
// remote.Client.ReviewMoved, which fails with CodeNotFound ("remote: review
// id not found for change set").
func TestZZRev1F2iRemoteFileChangedNewFileNotMarked(t *testing.T) {
	repo := t.TempDir()
	runGitEmbed(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "k.txt"), []byte("k1\nk2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "n.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitEmbed(t, repo, "add", ".")
	runGitEmbed(t, repo, "commit", "-m", "initial")
	if err := os.WriteFile(filepath.Join(repo, "k.txt"), []byte("k1\nK2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         repo,
		WorkspaceID:  "ws-rev1f2i-remote",
		Machine:      "remote-box",
		PollInterval: 30 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/remote/project",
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
	t.Cleanup(func() { client.Close() })
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	opened := make(chan Event, 8)
	fm := &fakeMaker{}
	ed, err := newEditor(Options{
		Root:     "/remote/project",
		Remote:   client,
		StateDir: t.TempDir(),
		OnEvent: func(ev Event) {
			if ev.Kind == EvOpened || ev.Kind == EvOpenFailed {
				opened <- ev
			}
		},
	}, fm.make)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := ed.Close(); err != nil {
			t.Errorf("close: %v", err)
			return
		}
		<-ed.Done()
	})
	if err := ed.Attach(0); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("n.txt", Lines{}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-opened:
		if ev.Kind != EvOpened {
			t.Fatalf("expected EvOpened, got %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for EvOpened")
	}
	if err := ed.Run(CmdReviewPane); err != nil {
		t.Fatal(err)
	}

	var cov, txt string
	waitFor(t, "remote review loaded", func() bool {
		done := make(chan struct{})
		ed.cl.do(func(_ port.Host, ws *ui.Workspace) {
			txt = ws.ReviewText()
			cov, _ = ws.Coverage()
			close(done)
		})
		<-done
		return strings.Contains(txt, "k.txt") && !strings.Contains(cov, "loading")
	})
	waitFor(t, "remote review settled", func() bool {
		var busy bool
		done := make(chan struct{})
		ed.cl.do(func(_ port.Host, ws *ui.Workspace) {
			busy = ws.Busy()
			cov, _ = ws.Coverage()
			close(done)
		})
		<-done
		return !busy
	})

	if err := os.WriteFile(filepath.Join(repo, "brandnew.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ed.FileChanged("brandnew.txt"); err != nil {
		t.Fatalf("FileChanged(brandnew.txt): %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		done := make(chan struct{})
		ed.cl.do(func(_ port.Host, ws *ui.Workspace) {
			txt = ws.ReviewText()
			cov, _ = ws.Coverage()
			close(done)
		})
		<-done
		if strings.Contains(cov, "changed since loaded") && strings.Contains(txt, "WITHDRAWN") {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	first, _, _ := strings.Cut(txt, "\n")
	t.Fatalf("remote FileChanged(\"brandnew.txt\") never marked changed since loaded: cov=%q, first=%q", cov, first)
}
