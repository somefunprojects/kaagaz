package embed

// Reviewer's attacks on the review text in pages over the remote path
// (showReviewAsText, reached through the remote server's dt socket):
// failing tests only.

import (
	"bytes"
	"context"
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

// opCounter counts the review loads the editor asks the remote server for
// (what the server reads off the editor's link).
type opCounter struct {
	io.ReadWriteCloser
	mu  sync.Mutex
	buf bytes.Buffer
}

func (c *opCounter) Read(p []byte) (int, error) {
	n, err := c.ReadWriteCloser.Read(p)
	c.mu.Lock()
	c.buf.Write(p[:n])
	c.mu.Unlock()
	return n, err
}

func (c *opCounter) loads() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return bytes.Count(c.buf.Bytes(), []byte(`"op":"`+remote.OpReviewLoad+`"`))
}

type rtRemote struct {
	dt      *wire.Client
	counter *opCounter
}

// rtRemoteRig: a remote repository of files changed (each with lines added
// lines), a remote editor attached to it, and a dt client of the remote
// server with the given frame bound (0: the default).
func rtRemoteRig(t *testing.T, files, lines, frame int) rtRemote {
	t.Helper()
	repo := t.TempDir()
	runGitEmbed(t, repo, "init", "-b", "main")
	for i := 0; i < files; i++ {
		p := filepath.Join(repo, fmt.Sprintf("f%03d.go", i))
		if err := os.WriteFile(p, []byte("package app\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGitEmbed(t, repo, "add", ".")
	runGitEmbed(t, repo, "commit", "-m", "initial")
	for i := 0; i < files; i++ {
		var b strings.Builder
		b.WriteString("package app\n\n")
		for j := 0; j < lines; j++ {
			fmt.Fprintf(&b, "var V%03d_%05d = \"a line of the remote review, ünïcødé <&>\"\n", i, j)
		}
		if err := os.WriteFile(filepath.Join(repo, fmt.Sprintf("f%03d.go", i)), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	srv, err := server.New(server.Options{Root: repo, WorkspaceID: "ws-rt-rev", Machine: "remote-box", PollInterval: 30 * time.Millisecond, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	dtL := inproc.Listen(fmt.Sprintf("embed-dt-rt-rev-%p", t))
	t.Cleanup(func() { dtL.Close() })
	go func() { _ = srv.ServeDTListener(ctx, dtL) }()
	counter := &opCounter{}
	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/remote/host/rt",
		Dial: func(context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			counter.ReadWriteCloser = c2
			go func() { _ = srv.ServeStream(ctx, counter) }()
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
	ed, err := newEditor(Options{Root: "/remote/host/rt", Remote: client, StateDir: t.TempDir()}, fm.make)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := ed.Close(); err != nil {
			t.Errorf("close: %v", err) // a refused Close never reaches Done: do not wait
			return
		}
		<-ed.Done() // Close's own StateDir writes end at Done: before TempDir's removal
	})
	if err := ed.Attach(0); err != nil {
		t.Fatal(err)
	}
	// no file opened: the editor has no workspace, so every page is
	// answered by showReviewAsText (the remote path)
	rw, err := dtL.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dt, err := wire.NewClient(ctx, rw, wire.Options{Peer: "dt-rt-rev", Workspace: wire.Workspace{ID: "ws-rt-rev"}, MaxFrame: frame})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dt.Close() })
	return rtRemote{dt: dt, counter: counter}
}

// all is kgz review text --all over the dt socket.
func (r rtRemote) all(ctx context.Context) (string, int, error) {
	var b strings.Builder
	version := ""
	for page := 1; ; page++ {
		v, err := r.dt.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: page, Version: version})
		if err != nil {
			return "", 0, fmt.Errorf("page %d: %w", page, err)
		}
		version = v.Version
		b.WriteString(v.Text)
		if v.Page >= v.Pages {
			return b.String(), v.Pages, nil
		}
	}
}

// TestZZRevRTRemoteSmallFrameIsPaged: a dt client that negotiated frames
// smaller than the default (wire allows down to MinMaxFrame) asks for the
// review text of a remote review bigger than its frame. The promise: pages
// that each fit the caller's frame, never "the answer is larger than a
// frame". The remote editor pages for its own link to the server instead.
func TestZZRevRTRemoteSmallFrameIsPaged(t *testing.T) {
	r := rtRemoteRig(t, 3, 40, 4096)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	text, pages, err := r.all(ctx)
	if err != nil {
		t.Fatalf("review text over a 4 KiB dt link: %v", err)
	}
	if pages < 2 || !strings.Contains(text, "f002.go") {
		t.Fatalf("premise: a text over one 4 KiB frame (%d pages, %d bytes)", pages, len(text))
	}
}

// TestZZRevRTRemoteSharesTheBuild: kgz review text --all over the remote
// path on a review of more than one page. The promise: a second request
// for the same text shares the build. Each page must not load and build the
// whole review again (N pages, N remote loads: --all costs N times one
// load, and a review that takes seconds to load runs out of kgz's 60 s).
func TestZZRevRTRemoteSharesTheBuild(t *testing.T) {
	t.Skip("known gap (manager, 2026-11-26): the remote path loads the review once per page; cost stated in DECISIONS; its own later landing")
	r := rtRemoteRig(t, 20, 1200, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	before := r.counter.loads()
	t0 := time.Now()
	text, pages, err := r.all(ctx)
	if err != nil {
		t.Fatal(err)
	}
	loads := r.counter.loads() - before
	t.Logf("%d pages, %d bytes, %d remote review loads, %v", pages, len(text), loads, time.Since(t0).Round(time.Millisecond))
	if pages < 2 {
		t.Fatalf("premise: more than one page (%d pages, %d bytes)", pages, len(text))
	}
	if loads > 1 {
		t.Errorf("--all of %d pages loaded the remote review %d times", pages, loads)
	}
}
