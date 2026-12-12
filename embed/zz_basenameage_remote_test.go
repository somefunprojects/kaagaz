package embed

import (
	"context"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/ui"
)

// A remote editor's header names the base's ref and its age as the server
// read them: the commit time crosses the wire with the change set.
func TestZZRemoteBaseHeaderNameAndAge(t *testing.T) {
	repo := t.TempDir()
	old := "@" + strconv.FormatInt(time.Now().Add(-125*24*time.Hour).Unix(), 10) + " +0000"
	oldGit := func(args ...string) string {
		t.Helper()
		cmd := testgit.Command(repo, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = append(cmd.Env, "GIT_COMMITTER_DATE="+old, "GIT_AUTHOR_DATE="+old)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	oldGit("init", "-q", "-b", "main")
	baseWrite(t, repo, "app.go", "package app\n\nfunc V() int { return 1 }\n")
	oldGit("add", ".")
	oldGit("commit", "-q", "-m", "base")
	m1 := oldGit("rev-parse", "HEAD")
	baseGit(t, repo, "update-ref", "refs/remotes/origin/main", m1)
	baseGit(t, repo, "switch", "-q", "-c", "feat")
	baseWrite(t, repo, "app.go", "package app\n\nfunc V() int { return 2 }\n")
	baseGit(t, repo, "commit", "-q", "-am", "feat")

	srv, err := server.New(server.Options{Root: repo, WorkspaceID: "ws-zz-age", Machine: "remote-box", PollInterval: 30 * time.Millisecond, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	virtualRoot := "/remote/host/project"
	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: virtualRoot,
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() { _ = srv.ServeStream(dctx, c2) }()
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
	opened := make(chan Event, 8)
	fm := &fakeMaker{}
	ed, err := newEditor(Options{Root: virtualRoot, Remote: client, StateDir: t.TempDir(), OnEvent: func(ev Event) {
		if ev.Kind == EvOpened || ev.Kind == EvOpenFailed {
			opened <- ev
		}
	}}, fm.make)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ed.CloseDiscard()
		<-ed.Done()
	}()
	if err := ed.Attach(0); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("app.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-opened:
		if ev.Kind != EvOpened {
			t.Fatalf("expected EvOpened, got %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for EvOpened")
	}
	if err := ed.Run(CmdReviewPane); err != nil {
		t.Fatal(err)
	}
	want := "base " + m1[:12] + " · merge base with origin/main · 4 months old · read by host"
	var txt string
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		done := make(chan struct{})
		ed.cl.do(func(_ port.Host, w *ui.Workspace) {
			txt = w.ReviewText()
			close(done)
		})
		<-done
		if strings.Contains(txt, want) {
			return
		}
	}
	t.Fatalf("remote review text missed %q:\n%s", want, txt)
}
