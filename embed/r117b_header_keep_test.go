package embed

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
)

// R117 B (base bytes from git) keep test, written on the object reader's
// path before the load's base bytes came from git: the review's header
// line, embedded and on a remote, is byte for byte what it was, and the
// base's lines the review shows removed (a modified file, a CRLF file, a
// deleted file) are in its text.
func TestR117BBaseHeaderKeep(t *testing.T) {
	mk := func(t *testing.T) (string, string) {
		root := baseRepo(t)
		baseWrite(t, root, "crlf.txt", "one\r\ntwo\r\nthree\r\n")
		baseWrite(t, root, "gone.go", "package a\n\nvar GoneAway = 1\n")
		baseGit(t, root, "add", ".")
		baseGit(t, root, "commit", "-q", "-m", "more")
		head := baseGit(t, root, "rev-parse", "HEAD")
		baseWrite(t, root, "a.go", strings.Replace(sample, "package a", "package a // edited", 1))
		baseWrite(t, root, "crlf.txt", "one\r\nTWO-NOW\r\nthree\r\n")
		baseGit(t, root, "rm", "-q", "gone.go")
		return root, head
	}
	removed := []string{"\n-package a\n-\n-var GoneAway = 1\n", "\n-package a\n+package a // edited\n", "\n-two\\r\\n\n+TWO-NOW\\r\\n\n"}
	check := func(t *testing.T, text, wantFirst string) {
		t.Helper()
		first, _, _ := strings.Cut(text, "\n")
		if first != wantFirst {
			t.Fatalf("header %q, want %q\n%s", first, wantFirst, text)
		}
		for _, r := range removed {
			if !strings.Contains(text, r) {
				t.Errorf("the base's lines %q are not in the review:\n%s", r, text)
			}
		}
	}

	t.Run("embedded", func(t *testing.T) {
		root, head := mk(t)
		r := newRig(t, Options{Root: root})
		r.open("a.go", Lines{})
		check(t, r.reviewText(), "base "+head[:12]+" · session start · this worktree only")
	})

	t.Run("remote", func(t *testing.T) {
		root, head := mk(t)
		srv, err := server.New(server.Options{Root: root, WorkspaceID: "ws-r117b", Machine: "box", PollInterval: 30 * time.Millisecond, PingInterval: -1})
		if err != nil {
			t.Fatal(err)
		}
		defer srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		client, err := remote.NewClient(ctx, remote.ClientOptions{
			Root: "/remote/project",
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
		fm := &fakeMaker{}
		ed, err := newEditor(Options{Root: "/remote/project", Remote: client, StateDir: t.TempDir()}, fm.make)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			ed.CloseDiscard()
			<-ed.Done()
		}()
		select {
		case <-ed.ready:
		case <-ctx.Done():
			t.Fatal("editor never ready")
		}
		v, err := (lateControl{e: ed, id: "ws-r117b"}).Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		if err != nil {
			t.Fatal(err)
		}
		check(t, v.Text, "base "+head[:12]+" · session start · read by host · this worktree only")
	})
}
