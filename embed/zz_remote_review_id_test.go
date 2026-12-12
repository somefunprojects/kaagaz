package embed

import (
	"context"
	"encoding/json"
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
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/ui"
)

// remoteIDRepo is a repository with k.txt changed against its one commit
// and n.txt unchanged, served by a remote server over a pipe.
func remoteIDRepo(t *testing.T, ctx context.Context) (string, *remote.Client) {
	t.Helper()
	repo := t.TempDir()
	runGitEmbed(t, repo, "init", "-b", "main")
	for name, body := range map[string]string{"k.txt": "k1\nk2\n", "n.txt": "one\n"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGitEmbed(t, repo, "add", ".")
	runGitEmbed(t, repo, "commit", "-m", "initial")
	if err := os.WriteFile(filepath.Join(repo, "k.txt"), []byte("k1\nK2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(server.Options{Root: repo, WorkspaceID: "ws-remote-review-id", Machine: "remote-box",
		PollInterval: 30 * time.Millisecond, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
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
	return repo, client
}

// A remote editor's look answers as a local one does: a clean look leaves
// the head as it was (not "checking for changes…"), on the first load and
// on the one a listed file's write brings, and a write a look finds marks
// the review changed since loaded.
func TestZZRemoteReviewIDCleanLookThenWrite(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	repo, client := remoteIDRepo(t, ctx)

	opened := make(chan Event, 8)
	fm := &fakeMaker{}
	ed, err := newEditor(Options{
		Root: "/remote/project", Remote: client, StateDir: t.TempDir(),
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
	read := func() (cov, txt string, busy bool) {
		done := make(chan struct{})
		ed.cl.do(func(_ port.Host, ws *ui.Workspace) {
			txt = ws.ReviewText()
			cov, _ = ws.Coverage()
			busy = ws.Busy()
			close(done)
		})
		<-done
		return
	}
	waitFor(t, "remote review loaded and settled", func() bool {
		cov, txt, busy := read()
		return strings.Contains(txt, "k.txt") && !strings.Contains(cov, "loading") && !busy
	})

	// A clean look: n.txt is open, unlisted and unchanged, so the host's
	// report of it asks the server whether the tree moved. It did not.
	cleanLook := func(when string) {
		t.Helper()
		if err := ed.FileChanged("n.txt"); err != nil {
			t.Fatal(err)
		}
		var cov string
		settled := 0
		for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline) && settled < 10; time.Sleep(50 * time.Millisecond) {
			var busy bool
			cov, _, busy = read()
			if !busy && !strings.Contains(cov, claim.Unconfirmed) {
				settled++
			} else {
				settled = 0
			}
		}
		if strings.Contains(cov, claim.Unconfirmed) || strings.Contains(cov, claim.ChangedShort) {
			t.Fatalf("%s: a clean remote look left the head at %q", when, cov)
		}
	}
	cleanLook("first load")

	// A write to a listed file: the server's watch reports it and the review
	// loads again, as a local one does on a report. The new load's look must
	// answer for it too (its own id, not the first load's).
	if err := os.WriteFile(filepath.Join(repo, "k.txt"), []byte("k1\nK2\nk3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the review loaded again with k.txt's write", func() bool {
		cov, txt, busy := read()
		return strings.Contains(txt, "k3") && !strings.Contains(cov, "loading") && !busy
	})
	cleanLook("second load")

	// A write no report covers as a listed file's: a look finds it.
	if err := os.WriteFile(filepath.Join(repo, "fresh.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ed.FileChanged("fresh.txt"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "changed since loaded", func() bool {
		cov, _, _ := read()
		return strings.Contains(cov, claim.ChangedShort)
	})
}

// The id rides on the change set, and on its copies only: each load has its
// own, SplitWith's copy carries it, and no JSON round trip keeps it.
func TestZZRemoteReviewIDRidesTheChangeSet(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	repo, client := remoteIDRepo(t, ctx)

	if _, err := client.ReviewMoved(ctx, nil); err == nil {
		t.Fatal("ReviewMoved(nil) answered")
	}
	cs1, _, err := client.LoadReview(ctx, "", changeset.Options{})
	if err != nil {
		t.Fatal(err)
	}
	cs2, _, err := client.LoadReview(ctx, "", changeset.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if cs1.RemoteReviewID == "" || cs1.RemoteReviewID == cs2.RemoteReviewID {
		t.Fatalf("two loads' ids: %q, %q", cs1.RemoteReviewID, cs2.RemoteReviewID)
	}
	cp := gounits.SplitWith(cs2, nil)
	if cp == cs2 || cp.RemoteReviewID != cs2.RemoteReviewID {
		t.Fatalf("SplitWith's copy id %q, want %q", cp.RemoteReviewID, cs2.RemoteReviewID)
	}
	if moved, err := client.ReviewMoved(ctx, cp); err != nil || moved != "" {
		t.Fatalf("clean look at the copy: moved=%q err=%v", moved, err)
	}

	raw, err := json.Marshal(cp)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), cp.RemoteReviewID) {
		t.Fatalf("JSON carries the id: %s", raw)
	}
	var back changeset.ChangeSet
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.RemoteReviewID != "" {
		t.Fatalf("round trip kept id %q", back.RemoteReviewID)
	}
	if _, err := client.ReviewMoved(ctx, &back); err == nil {
		t.Fatal("a change set with no id answered")
	}

	if err := os.WriteFile(filepath.Join(repo, "k.txt"), []byte("k1\nK2\nk3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, cs := range []*changeset.ChangeSet{cs1, cp} {
		if moved, err := client.ReviewMoved(ctx, cs); err != nil || moved == "" {
			t.Fatalf("look after a write: moved=%q err=%v", moved, err)
		}
	}
}
