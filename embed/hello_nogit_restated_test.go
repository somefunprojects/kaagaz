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

// Restated for the 2026-12-04 ruling (HELLO never spawns git nor calls the
// host's ReviewBase; before any resolve it states an empty Base and
// BaseLabel "not resolved yet"). The originals, byte-identical, are skipped
// by name in zz_skips_test.go:
//
//	TestZZMB3RemoteHelloBeforeLoadStatesMergeBase (zz_mb3_remote_hello_test.go)
//	TestZZLateRemoteOfflineHelloBaseMovesBeforeLoad (zz_late_mergebase_test.go)

// Superseded by 2026-12-04 ruling: HELLO never spawns git or calls ReviewBase.
// Before the first review load, remote HELLO must NOT leak the session-start
// HEAD pin (featHead) as Base; it states empty Base and BaseLabel
// "not resolved yet", and states the merge base once the review loads.
func TestHelloNoGitRestatedMB3RemoteHelloBeforeLoad(t *testing.T) {
	repo := t.TempDir()
	baseGit(t, repo, "init", "-q", "-b", "main")
	baseWrite(t, repo, "app.go", "package app\n\nfunc V() int { return 1 }\n")
	baseGit(t, repo, "add", ".")
	baseGit(t, repo, "commit", "-q", "-m", "base")
	_ = baseGit(t, repo, "rev-parse", "HEAD")
	baseGit(t, repo, "switch", "-q", "-c", "feat")
	baseWrite(t, repo, "app.go", "package app\n\nfunc V() int { return 2 }\n")
	baseGit(t, repo, "commit", "-q", "-am", "feat")
	featHead := baseGit(t, repo, "rev-parse", "HEAD")

	srv, err := server.New(server.Options{Root: repo, WorkspaceID: "ws-mb3-hello", Machine: "remote-box", PollInterval: 30 * time.Millisecond, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/remote/host/project",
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
	defer client.Close()
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}
	fm := &fakeMaker{}
	ed, err := newEditor(Options{Root: "/remote/host/project", Remote: client, StateDir: t.TempDir()}, fm.make)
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
	ws := lateControl{e: ed, id: "ws-mb3-hello"}.Workspace()
	if ws.Base != "" || ws.BaseLabel != "not resolved yet" {
		why := ""
		if ws.Base == featHead {
			why = " (leaked the session-start HEAD pin)"
		}
		t.Fatalf("HELLO before the first load = %+v%s, want empty Base and BaseLabel \"not resolved yet\"", ws, why)
	}
}

// SMALL (63c88bbf2): When a remote editor is offline at New on main (no
// upstream), Control.Workspace() (HELLO) asks review.base before any review
// load and states commit C1 as HELLO.Base, but does not pin it. If C2 is
// committed on main before the first review load, loadRemoteReview sends
// sessionHead="" and pins/loads C2 instead of C1.
func TestHelloNoGitRestatedLateRemoteOfflineHelloBeforeLoad(t *testing.T) {
	repo := t.TempDir()
	baseGit(t, repo, "init", "-q", "-b", "main")
	baseWrite(t, repo, "app.go", "package app\n\nfunc V() int { return 1 }\n")
	baseGit(t, repo, "add", ".")
	baseGit(t, repo, "commit", "-q", "-m", "c1")
	c1 := baseGit(t, repo, "rev-parse", "HEAD")

	srv, err := server.New(server.Options{Root: repo, WorkspaceID: "ws-late-hello", Machine: "box", PollInterval: 30 * time.Millisecond, PingInterval: -1})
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
			c1c, c2c := net.Pipe()
			go func() { _ = srv.ServeStream(dctx, c2c) }()
			return c1c, nil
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

	wsBefore := (lateControl{e: ed, id: "ws-late-hello"}).Workspace()
	if wsBefore.Base != "" || wsBefore.BaseLabel != "not resolved yet" {
		t.Fatalf("HELLO before first load = %+v, want empty Base and BaseLabel \"not resolved yet\" (HELLO never calls review.base)", wsBefore)
	}

	// Another commit lands on main before the first review load.
	baseWrite(t, repo, "app.go", "package app\n\nfunc V() int { return 2 }\n")
	baseGit(t, repo, "commit", "-q", "-am", "c2")
	c2 := baseGit(t, repo, "rev-parse", "HEAD")

	v, err := (lateControl{e: ed, id: "ws-late-hello"}).Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	if err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(v.Text, "\n")
	if !strings.HasPrefix(first, "base "+c2[:12]) {
		t.Fatalf("first review loaded against %q, want %s (first commit seen on load)", first, c2[:12])
	}
	wsAfter := (lateControl{e: ed, id: "ws-late-hello"}).Workspace()
	if wsAfter.Base != c2 || wsAfter.BaseLabel != "pinned on connect (offline at start)" {
		t.Fatalf("HELLO after first load = %+v, want base %q and label \"pinned on connect (offline at start)\" (c1 was %s)", wsAfter, c2, c1[:12])
	}
}
