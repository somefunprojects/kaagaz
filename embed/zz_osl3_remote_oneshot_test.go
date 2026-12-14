package embed

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// osl3HookConn wraps the server's side of the remote workspace stream so tests
// can count OpReviewLoad / OpReviewMoved RPCs and optionally mutate the remote
// repo on disk right when OpReviewMoved arrives (after OpReviewLoad finished).
type osl3HookConn struct {
	io.ReadWriteCloser
	mu          sync.Mutex
	buf         bytes.Buffer
	movedSeen   int
	onNextMoved func()
}

func (c *osl3HookConn) Read(p []byte) (int, error) {
	n, err := c.ReadWriteCloser.Read(p)
	if n > 0 {
		var hook func()
		c.mu.Lock()
		c.buf.Write(p[:n])
		if cnt := bytes.Count(c.buf.Bytes(), []byte(`"op":"`+remote.OpReviewMoved+`"`)); cnt > c.movedSeen {
			c.movedSeen = cnt
			hook = c.onNextMoved
			c.onNextMoved = nil
		}
		c.mu.Unlock()
		if hook != nil {
			hook()
		}
	}
	return n, err
}

func (c *osl3HookConn) counts() (loads, moved int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := c.buf.Bytes()
	return bytes.Count(b, []byte(`"op":"`+remote.OpReviewLoad+`"`)),
		bytes.Count(b, []byte(`"op":"`+remote.OpReviewMoved+`"`))
}

func (c *osl3HookConn) armNextMoved(fn func()) {
	c.mu.Lock()
	c.onNextMoved = fn
	c.mu.Unlock()
}

func osl3RemoteRig(t *testing.T, repo string, frame int) (*wire.Client, *server.Server, *osl3HookConn) {
	t.Helper()
	srv, err := server.New(server.Options{
		Root:         repo,
		WorkspaceID:  "ws-osl3-remote",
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

	dtL := inproc.Listen(fmt.Sprintf("embed-dt-osl3-%p", t))
	t.Cleanup(func() { dtL.Close() })
	go func() { _ = srv.ServeDTListener(ctx, dtL) }()

	hook := &osl3HookConn{}
	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/remote/host/osl3",
		Dial: func(context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			hook.ReadWriteCloser = c2
			go func() { _ = srv.ServeStream(ctx, hook) }()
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

	fm := &fakeMaker{}
	ed, err := newEditor(Options{Root: "/remote/host/osl3", Remote: client, StateDir: t.TempDir()}, fm.make)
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

	rw, err := dtL.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dt, err := wire.NewClient(ctx, rw, wire.Options{
		Peer:      "dt-osl3",
		Workspace: wire.Workspace{ID: "ws-osl3-remote"},
		MaxFrame:  frame,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dt.Close() })
	return dt, srv, hook
}

func osl3MakeRemoteRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGitEmbed(t, repo, "init", "-b", "main")
	for i := 0; i < 3; i++ {
		p := filepath.Join(repo, fmt.Sprintf("f%02d.go", i))
		if err := os.WriteFile(p, []byte("package app\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGitEmbed(t, repo, "add", ".")
	runGitEmbed(t, repo, "commit", "-m", "initial")
	for i := 0; i < 3; i++ {
		var b strings.Builder
		b.WriteString("package app\n\n")
		for j := 0; j < 25; j++ {
			fmt.Fprintf(&b, "var V%02d_%03d = \"remote review text line %d\"\n", i, j, j)
		}
		if err := os.WriteFile(filepath.Join(repo, fmt.Sprintf("f%02d.go", i)), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return repo
}

// Attack 2 (end-to-end remote workspace): verify a real remote workspace's
// one-shot load carries its ChangeSet and RemoteReviewID, runs OpReviewMoved
// once per ask, answers a plain review when unchanged (no permanent NOT
// CHECKED false alarm), heads WITHDRAWN / NOT CHECKED and refuses bare page 2
// when a file changes or OpReviewMoved fails, and handles an unborn remote
// repo cleanly.
func TestZZOsl3RemoteOneshotLook(t *testing.T) {
	const wantRefusal = "the review changed or could not be checked since it was loaded (page 1 says which): ask again from page 1, or ask page 2 with page 1's version"

	t.Run("clean_write_before_look_and_paging", func(t *testing.T) {
		repo := osl3MakeRemoteRepo(t)
		dt, _, hook := osl3RemoteRig(t, repo, 2048)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		// 1. Clean remote ask: runs 1 load + 1 moved look, answers PLAIN (no NOT CHECKED).
		p1, err := dt.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 1})
		if err != nil {
			t.Fatalf("clean remote p1: %v", err)
		}
		loads, moved := hook.counts()
		if loads != 1 || moved != 1 {
			t.Fatalf("clean remote p1 RPCs: loads=%d moved=%d, want 1 and 1", loads, moved)
		}
		if p1.Pages < 2 {
			t.Fatalf("premise: expected multi-page remote review at MaxFrame=2048, got %d pages", p1.Pages)
		}
		first, _, _ := strings.Cut(p1.Text, "\n")
		if strings.HasPrefix(first, "WITHDRAWN") || strings.HasPrefix(first, "NOT CHECKED") {
			t.Fatalf("clean remote review got false head: %q", first)
		}

		// 2. Mutate a remote file right before OpReviewMoved runs: page 1 must be WITHDRAWN.
		hook.armNextMoved(func() {
			_ = os.WriteFile(filepath.Join(repo, "f00.go"), []byte("package app\n\nvar ChangedBeforeLook = 1\n"), 0o644)
		})
		wdP1, err := dt.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 1})
		if err != nil {
			t.Fatalf("mutated remote p1: %v", err)
		}
		wdFirst, _, _ := strings.Cut(wdP1.Text, "\n")
		if !strings.HasPrefix(wdFirst, "WITHDRAWN (changed since loaded:") {
			t.Fatalf("mutated remote p1 first=%q, want WITHDRAWN", wdFirst)
		}

		// 3. Same mutation on page 2 with NO version -> refused CodeBadRequest!
		hook.armNextMoved(func() {
			_ = os.WriteFile(filepath.Join(repo, "f00.go"), []byte("package app\n\nvar ChangedBeforeLook = 2\n"), 0o644)
		})
		_, err = dt.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 2})
		var we *wire.Error
		if !errors.As(err, &we) || we.Code != wire.CodeBadRequest || we.Msg != wantRefusal {
			t.Fatalf("mutated remote p2 no version: err=%v, want CodeBadRequest %q", err, wantRefusal)
		}

		// 4. Clean ask after mutation -> fresh load sees new content, look is clean -> plain!
		pClean, err := dt.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 1})
		if err != nil {
			t.Fatalf("recovery remote p1: %v", err)
		}
		cleanFirst, _, _ := strings.Cut(pClean.Text, "\n")
		if strings.HasPrefix(cleanFirst, "WITHDRAWN") || strings.HasPrefix(cleanFirst, "NOT CHECKED") {
			t.Fatalf("recovery remote p1 got head: %q", cleanFirst)
		}
		var full strings.Builder
		full.WriteString(pClean.Text)
		for p := 2; p <= pClean.Pages; p++ {
			v, err := dt.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: p, Version: pClean.Version})
			if err != nil {
				t.Fatalf("recovery remote p%d: %v", p, err)
			}
			full.WriteString(v.Text)
		}
		if !strings.Contains(full.String(), "ChangedBeforeLook = 2") {
			t.Fatalf("recovery remote review missing updated content")
		}
	})

	t.Run("remote_look_error_heads_not_checked_and_refuses_page2_noversion", func(t *testing.T) {
		repo := osl3MakeRemoteRepo(t)
		dt, srv, _ := osl3RemoteRig(t, repo, 2048)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		// Simulate server restart / cache miss on OpReviewMoved.
		srv.Register(remote.OpReviewMoved, func(context.Context, *wire.Request) (any, error) {
			return nil, wire.Errorf(wire.CodeNotFound, "review is not cached on server")
		})

		ncP1, err := dt.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 1})
		if err != nil {
			t.Fatalf("remote look error p1: %v", err)
		}
		ncFirst, _, _ := strings.Cut(ncP1.Text, "\n")
		if !strings.HasPrefix(ncFirst, "NOT CHECKED (changes since loaded unknown:") {
			t.Fatalf("remote look error p1 first=%q, want NOT CHECKED", ncFirst)
		}
		_, err = dt.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 2})
		var we *wire.Error
		if !errors.As(err, &we) || we.Code != wire.CodeBadRequest || we.Msg != wantRefusal {
			t.Fatalf("remote look error p2 no version: err=%v, want CodeBadRequest %q", err, wantRefusal)
		}
	})

	t.Run("unborn_remote_repo_clean_no_false_not_checked", func(t *testing.T) {
		repo := t.TempDir()
		runGitEmbed(t, repo, "init", "-b", "main")
		if err := os.WriteFile(filepath.Join(repo, "hello.go"), []byte("package hello\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		dt, _, hook := osl3RemoteRig(t, repo, 4096)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		v, err := dt.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 1})
		if err != nil {
			t.Fatalf("unborn remote ask: %v", err)
		}
		loads, moved := hook.counts()
		if loads != 1 || moved != 1 {
			t.Fatalf("unborn remote RPCs: loads=%d moved=%d, want 1 and 1", loads, moved)
		}
		first, _, _ := strings.Cut(v.Text, "\n")
		if strings.HasPrefix(first, "WITHDRAWN") || strings.HasPrefix(first, "NOT CHECKED") {
			t.Fatalf("unborn remote repo got false head: %q", first)
		}
		if !strings.Contains(v.Text, "hello.go") {
			t.Fatalf("unborn remote review missing hello.go:\n%s", v.Text)
		}
	})
}
