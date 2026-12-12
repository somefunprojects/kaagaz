package embed

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
)

// SMALL (63c88bbf2): In loadRemoteReview, late pinning checks only
// strings.HasPrefix(cs.Base.Spec, "HEAD, on "), missing BaseNoDefault
// ("HEAD, no default branch"). On an offline-at-start remote repo with no
// default branch, the base is never pinned on connect and moves on every
// subsequent commit (unlike connected-at-New, which pins at New).
func TestZZLateRemoteOfflineNoDefaultBranchDoesNotPin(t *testing.T) {
	repo := t.TempDir()
	baseGit(t, repo, "init", "-q", "-b", "dev")
	baseWrite(t, repo, "app.go", "package app\n\nfunc V() int { return 1 }\n")
	baseGit(t, repo, "add", ".")
	baseGit(t, repo, "commit", "-q", "-m", "d1")
	d1 := baseGit(t, repo, "rev-parse", "HEAD")

	srv, err := server.New(server.Options{Root: repo, WorkspaceID: "ws-late-nodef", Machine: "box", PollInterval: 30 * time.Millisecond, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var online atomic.Bool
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
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && client.Status().State != remote.StateReconnecting {
		time.Sleep(10 * time.Millisecond)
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

	online.Store(true)
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	v1, err := (lateControl{e: ed, id: "ws-late-nodef"}).Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	if err != nil {
		t.Fatal(err)
	}
	first1, _, _ := strings.Cut(v1.Text, "\n")
	if !strings.HasPrefix(first1, "base "+d1[:12]) {
		t.Fatalf("premise: first load = %q, want %s", first1, d1[:12])
	}

	// Subsequent commit on dev must keep the pinned base d1, not move to d2.
	baseWrite(t, repo, "app.go", "package app\n\nfunc V() int { return 2 }\n")
	baseGit(t, repo, "commit", "-q", "-am", "d2")

	v2, err := (lateControl{e: ed, id: "ws-late-nodef"}).Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	if err != nil {
		t.Fatal(err)
	}
	first2, _, _ := strings.Cut(v2.Text, "\n")
	if !strings.HasPrefix(first2, "base "+d1[:12]) {
		t.Fatalf("second load moved base to %q instead of keeping pinned %s", first2, d1[:12])
	}
}
