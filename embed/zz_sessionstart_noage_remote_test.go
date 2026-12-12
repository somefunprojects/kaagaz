package embed

import (
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
)

// A remote editor's session-start pins state no age, however old the commit:
// the server's "session start" and the client's "pinned on connect".
func TestZZRemoteSessionPinsStateNoAge(t *testing.T) {
	old := "@" + strconv.FormatInt(time.Now().Add(-125*24*time.Hour).Unix(), 10) + " +0000"
	oldGit := func(t *testing.T, repo string, args ...string) string {
		t.Helper()
		cmd := testgit.Command(repo, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = append(cmd.Env, "GIT_COMMITTER_DATE="+old, "GIT_AUTHOR_DATE="+old)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	for _, offline := range []bool{false, true} {
		t.Run("offline="+strconv.FormatBool(offline), func(t *testing.T) {
			repo := t.TempDir()
			oldGit(t, repo, "init", "-q", "-b", "main")
			baseWrite(t, repo, "app.go", "package app\n\nfunc V() int { return 1 }\n")
			oldGit(t, repo, "add", ".")
			oldGit(t, repo, "commit", "-q", "-m", "base")
			pinned := oldGit(t, repo, "rev-parse", "HEAD")

			srv, err := server.New(server.Options{Root: repo, WorkspaceID: "ws-zz-pin", Machine: "box", PollInterval: 30 * time.Millisecond, PingInterval: -1})
			if err != nil {
				t.Fatal(err)
			}
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			var online atomic.Bool
			online.Store(!offline)
			client, err := remote.NewClient(ctx, remote.ClientOptions{
				Root: "/remote/project",
				Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
					if !online.Load() {
						return nil, errors.New("offline")
					}
					c1, c2 := net.Pipe()
					go func() { _ = srv.ServeStream(dctx, c2) }()
					return c1, nil
				},
				PingInterval: -1,
				BackoffMin:   15 * time.Millisecond,
				BackoffMax:   30 * time.Millisecond,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if offline {
				for end := time.Now().Add(2 * time.Second); time.Now().Before(end) && client.Status().State != remote.StateReconnecting; {
					time.Sleep(10 * time.Millisecond)
				}
			} else if err := client.WaitConnected(ctx); err != nil {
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
			want := "base " + pinned[:12] + " · session start · read by host"
			if offline {
				online.Store(true)
				if err := client.WaitConnected(ctx); err != nil {
					t.Fatal(err)
				}
				want = "base " + pinned[:12] + " · pinned on connect (offline at start) · read by host"
			}
			v, err := (lateControl{e: ed, id: "ws-zz-pin"}).Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
			if err != nil {
				t.Fatal(err)
			}
			if first, _, _ := strings.Cut(v.Text, "\n"); !strings.HasPrefix(first, want+" · ") {
				t.Fatalf("header = %q, want prefix %q", first, want)
			}
		})
	}
}
